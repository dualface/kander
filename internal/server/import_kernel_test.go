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
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestBoardImportShellRefinesKernel(t *testing.T) {
	t.Parallel()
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
			want, ok := boardimport.Step(initState, boardimport.CheckRecordLayout{IsAtomicRemnant: tc.remnant, UnderKander: tc.kander, KnownRecord: tc.known}, p)
			testassert.True(t, ok, "%s: kernel unexpectedly refused CheckRecordLayout", tc.name)

			err := checkImportRecordLayout([]string{tc.rel})
			wantReject := want.Layout == boardimport.LayoutDecisionRejectUnknownRecord
			testassert.Eq(t, wantReject, api.IsCode(err, api.CodeBoardRejected), "%s: layout=%v err=%v", tc.name, want.Layout, err)
		}
	})

	t.Run("choose-import-mode", func(t *testing.T) {
		setupEmptyProject := func(t *testing.T) (*Server, *project) {
			t.Helper()
			s, err := Open(Options{DataDir: FastTempDir(t)})
			testassert.NoErr(t, err)

			t.Cleanup(func() { _ = s.Close() })
			info, _, err := s.register(api.RegisterProject{Name: "demo"})
			testassert.NoErr(t, err)

			proj, err := s.project(info.ID)
			testassert.NoErr(t, err)

			return s, proj
		}
		source, _ := newImportFixture(t, "incoming")
		snap, err := board.ReadV1Directory(t.Context(), source, nil)
		testassert.NoErr(t, err)

		_, projEmpty := setupEmptyProject(t)
		wantDirect, _ := boardimport.Step(initState, boardimport.ChooseImportMode{TargetHasEntries: false, TargetHasProblems: false, TargetHasPersistentRecord: false}, p)

		var planEmpty sqliteImportPlan
		testassert.NoErr(t, projEmpty.readTx(t.Context(), func(r *board.ReadTx) error {
			var err error
			planEmpty, err = planSQLiteImport(r, snap, false)
			return err
		}))
		testassert.Eq(t, (wantDirect.Mode == boardimport.ImportModeMerge), planEmpty.merge, "empty target: kernel mode=%v shell merge=%v", wantDirect.Mode, planEmpty.merge)

		_, projRec := setupEmptyProject(t)
		testassert.NoErr(t, projRec.writeTx(t.Context(), func(tx *board.Tx) error {
			return tx.PutGroupDocument("00000000-dispatch-group", "existing.json", []byte(`{"task_id":"20261210-a-task"}`))
		}))

		wantMergeRec, _ := boardimport.Step(initState, boardimport.ChooseImportMode{TargetHasEntries: false, TargetHasProblems: false, TargetHasPersistentRecord: true}, p)

		var planRec sqliteImportPlan
		testassert.NoErr(t, projRec.readTx(t.Context(), func(r *board.ReadTx) error {
			var err error
			planRec, err = planSQLiteImport(r, snap, false)
			return err
		}))
		testassert.Eq(t, (wantMergeRec.Mode == boardimport.ImportModeMerge), planRec.merge, "persistent record target: kernel mode=%v shell merge=%v", wantMergeRec.Mode, planRec.merge)

		_, projCard := setupEmptyProject(t)
		testassert.NoErr(t, projCard.writeTx(t.Context(), func(tx *board.Tx) error {
			_, err := tx.NewTask(board.NewTaskInput{Kind: "chore", Slug: "existing", Title: "Existing", Language: "en"})
			return err
		}))

		wantMergeCard, _ := boardimport.Step(initState, boardimport.ChooseImportMode{TargetHasEntries: true, TargetHasProblems: false, TargetHasPersistentRecord: true}, p)

		var planCard sqliteImportPlan
		testassert.NoErr(t, projCard.readTx(t.Context(), func(r *board.ReadTx) error {
			var err error
			planCard, err = planSQLiteImport(r, snap, false)
			return err
		}))
		testassert.Eq(t, (wantMergeCard.Mode == boardimport.ImportModeMerge), planCard.merge, "card target: kernel mode=%v shell merge=%v", wantMergeCard.Mode, planCard.merge)
	})

	t.Run("admit-merge-refinement", func(t *testing.T) {
		target, shared := newImportFixture(t, "shared")
		source := filepath.Join(FastTempDir(t), "kanban")
		testassert.NoErr(t, os.CopyFS(source, os.DirFS(target)))

		editSpec(t, source, "backlog", shared, func(text string) string { return text + "\ndiverged\n" })
		addImportTask(t, source, "fresh")
		s, err := Open(Options{DataDir: FastTempDir(t)})
		testassert.NoErr(t, err)

		defer s.Close()
		proj, _ := importProject(t, s, target)
		snap, err := board.ReadV1Directory(t.Context(), source, nil)
		testassert.NoErr(t, err)

		for _, skip := range []bool{false, true} {
			_, kernelAdmit := boardimport.Step(initState, boardimport.AdmitMerge{HasConflicts: true, SkipConflicts: skip}, p)

			var plan sqliteImportPlan
			err := proj.readTx(t.Context(), func(r *board.ReadTx) error {
				var e error
				plan, e = planSQLiteImport(r, snap, skip)
				return e
			})
			testassert.False(t, kernelAdmit && err != nil, "skip=%v: kernel admitted but shell failed: %v", skip, err)
			testassert.False(t, !kernelAdmit && !api.IsCode(err, api.CodeBoardRejected), "skip=%v: kernel refused but shell returned %v", skip, err)
			testassert.False(t, kernelAdmit && len(plan.addedCards) != 1, "skip=%v: added=%d, want 1", skip, len(plan.addedCards))
		}
	})
}

func TestImportMergeMultiHopTransitiveClosure(t *testing.T) {
	t.Parallel()
	target, cardA := newImportFixture(t, "hop-a")
	source := filepath.Join(FastTempDir(t), "kanban")
	testassert.NoErr(t, os.CopyFS(source, os.DirFS(target)))

	editSpec(t, source, "backlog", cardA, func(text string) string { return text + "\nconflicting edit\n" })
	cardB := addImportTask(t, source, "hop-b")
	cardC := addImportTask(t, source, "hop-c")
	cardD := addImportTask(t, source, "hop-d")
	cardE := addImportTask(t, source, "clean-e")

	const planPath = ".kander/groups/00000000-review-archive-group/plans/plan-ab.json"
	writeImportFixture(t, source, planPath, mustJSON(t, map[string]any{"task_ids": []string{cardA, cardB}}))

	const groupPath = ".kander/groups/00000000-review-archive-group/plans/plan-bc.json"
	writeImportFixture(t, source, groupPath, mustJSON(t, map[string]any{"task_ids": []string{cardB, cardC}}))

	const batchPath = ".kander/groups/00000000-review-archive-group/batches/batch-cd.json"
	writeImportFixture(t, source, batchPath, mustJSON(t, map[string]any{"task_ids": []string{cardC, cardD}}))

	s, err := Open(Options{DataDir: FastTempDir(t)})
	testassert.NoErr(t, err)

	defer s.Close()
	proj, _ := importProject(t, s, target)
	beforeDigest := projectSnapshotDigest(t, proj)

	_, err = s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: false}, nil)
	expectCode(t, err, api.CodeBoardRejected)

	for _, id := range []string{cardA, cardB, cardC, cardD} {
		testassert.CheckContains(t, err.Error(), id, "strict rejection omitted transitive conflict %s: %v", id, err)
	}
	testassert.CheckNotContains(t, err.Error(), cardE, "strict rejection erroneously listed clean card %s: %v", cardE, err)
	testassert.Eq(t, projectSnapshotDigest(t, proj), beforeDigest, "strict rejection modified destination board")

	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	testassert.NoErr(t, err, "skipConflicts merge failed")
	testassert.Eq(t, res.AddedTasks, 1, "AddedTasks=%d, want 1", res.AddedTasks)

	wantSkipped := []api.ImportConflict{{Kind: "task", ID: cardA}, {Kind: "task", ID: cardB}, {Kind: "task", ID: cardC}, {Kind: "task", ID: cardD}}

	slices.SortFunc(wantSkipped, func(a, b api.ImportConflict) int { return strings.Compare(a.ID, b.ID) })
	testassert.True(t, slices.Equal(res.SkippedConflicts, wantSkipped), "SkippedConflicts=%+v, want %+v", res.SkippedConflicts, wantSkipped)
	testassert.NoErr(t, proj.readTx(t.Context(), func(r *board.ReadTx) error {
		if ok, err := r.TaskExists(cardE); err != nil || !ok {
			t.Fatalf("clean card %s was not copied", cardE)
		}
		for _, id := range []string{cardB, cardC, cardD} {
			if ok, err := r.TaskExists(id); err != nil || ok {
				t.Errorf("blocked card was copied: %s", id)
			}
		}
		return nil
	}))
}

func TestImportMergeIdenticalCardWithDifferentRecord(t *testing.T) {
	t.Parallel()
	target, cardU := newImportFixture(t, "ident-u")
	source := filepath.Join(FastTempDir(t), "kanban")
	testassert.NoErr(t, os.CopyFS(source, os.DirFS(target)))

	cardV := addImportTask(t, source, "peer-v")
	cardW := addImportTask(t, source, "clean-w")

	const diffRecord = ".kander/groups/00000000-review-archive-group/plans/disp-u.json"
	const sharedPlan = ".kander/groups/00000000-review-archive-group/plans/plan-uv.json"
	const onlyURecord = ".kander/groups/00000000-review-archive-group/plans/disp-u-only.json"
	writeImportFixture(t, target, diffRecord, mustJSON(t, map[string]any{"task_ids": []string{cardU}, "round": 1}))
	writeImportFixture(t, source, diffRecord, mustJSON(t, map[string]any{"task_ids": []string{cardU}, "round": 2}))
	writeImportFixture(t, source, sharedPlan, mustJSON(t, map[string]any{"task_ids": []string{cardU, cardV}}))
	writeImportFixture(t, source, onlyURecord, mustJSON(t, map[string]any{"task_ids": []string{cardU}, "round": 3}))

	s, err := Open(Options{DataDir: FastTempDir(t)})
	testassert.NoErr(t, err)

	defer s.Close()
	proj, _ := importProject(t, s, target)

	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	testassert.NoErr(t, err, "merge failed")
	testassert.True(t, slices.Equal(res.ExistingTasks, []string{cardU}), "ExistingTasks=%v, want [%s]", res.ExistingTasks, cardU)

	wantSkipped := []api.ImportConflict{{Kind: "review-plan", ID: "disp-u"}, {Kind: "task", ID: cardV}}
	testassert.True(t, slices.Equal(res.SkippedConflicts, wantSkipped), "SkippedConflicts=%+v, want %+v (cardU must not be listed as task conflict)", res.SkippedConflicts, wantSkipped)
	testassert.Eq(t, res.AddedTasks, 1, "AddedTasks=%d, want 1 (only clean-w)", res.AddedTasks)
	testassert.NoErr(t, proj.readTx(t.Context(), func(r *board.ReadTx) error {
		if ok, err := r.TaskExists(cardW); err != nil || !ok {
			t.Fatalf("clean card %s missing", cardW)
		}
		if ok, err := r.TaskExists(cardV); err != nil || ok {
			t.Errorf("blocked peer card %s was copied", cardV)
		}
		if _, found, err := r.ReadGroupDocument("00000000-review-archive-group", "plans/disp-u-only.json"); err != nil || found {
			t.Errorf("blocked dispatch disp-u-only.json was copied")
		}
		return nil
	}))
}

func TestImportMergeOperationRecordAndUnownedRetention(t *testing.T) {
	t.Parallel()
	target, cardA := newImportFixture(t, "op-a")
	source := filepath.Join(FastTempDir(t), "kanban")
	testassert.NoErr(t, os.CopyFS(source, os.DirFS(target)))

	editSpec(t, source, "backlog", cardA, func(text string) string { return text + "\nchanged\n" })
	cardB := addImportTask(t, source, "op-b")

	const opSharedAB = ".kander/operations/committed/0000000000000010-shared-ab.json"
	const opOnlyBlocked = ".kander/operations/committed/0000000000000011-only-a.json"
	const opUnowned = ".kander/operations/committed/0000000000000012-unowned.json"
	const opRemovedCard = ".kander/operations/committed/0000000000000013-removed.json"
	writeImportFixture(t, source, opSharedAB, mustJSON(t, map[string]any{"schema": 1, "operation_id": "0000000000000010-shared-ab", "phase": "committed", "revisions": map[string]any{cardA: 1, cardB: 1}}))
	writeImportFixture(t, source, opOnlyBlocked, mustJSON(t, map[string]any{"schema": 1, "operation_id": "0000000000000011-only-a", "phase": "committed", "revisions": map[string]any{cardA: 2}}))
	writeImportFixture(t, source, opUnowned, mustJSON(t, map[string]any{"schema": 1, "operation_id": "0000000000000012-unowned", "phase": "committed"}))
	writeImportFixture(t, source, opRemovedCard, mustJSON(t, map[string]any{"schema": 1, "operation_id": "0000000000000013-removed", "phase": "committed", "revisions": map[string]any{"20260101-deleted-everywhere-task": 1}}))

	s, err := Open(Options{DataDir: FastTempDir(t)})
	testassert.NoErr(t, err)

	defer s.Close()
	proj, _ := importProject(t, s, target)

	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	testassert.NoErr(t, err, "merge failed")
	testassert.False(t, res.AddedTasks != 1 || !slices.Equal(res.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: cardA}}), "unexpected merge result: %+v", res)
	testassert.NoErr(t, proj.readTx(t.Context(), func(r *board.ReadTx) error {
		if ok, err := r.TaskExists(cardB); err != nil || !ok {
			t.Errorf("expected card %s was not copied", cardB)
		}
		return nil
	}))
}

func TestImportMergeOrphanTargetClaimBlocksIncomingCard(t *testing.T) {
	t.Parallel()
	target, _ := newImportFixture(t, "existing")
	source, claimedID := newImportFixture(t, "orphan-claimed")
	safeID := addImportTask(t, source, "safe-new")

	s, err := Open(Options{DataDir: FastTempDir(t)})
	testassert.NoErr(t, err)

	defer s.Close()
	proj, _ := importProject(t, s, target)
	testassert.NoErr(t, proj.writeTx(t.Context(), func(tx *board.Tx) error {
		return proj.writeClaimTx(tx, claimRecord{TaskID: claimedID, Generation: 3})
	}))

	beforeDigest := projectSnapshotDigest(t, proj)

	_, err = s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: false}, nil)
	testassert.False(t, !api.IsCode(err, api.CodeBoardRejected) || !strings.Contains(err.Error(), claimedID), "orphan claim strict rejection: %v", err)
	testassert.Eq(t, projectSnapshotDigest(t, proj), beforeDigest, "strict rejection modified destination")

	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	testassert.NoErr(t, err, "skipConflicts merge failed")
	testassert.False(t, res.AddedTasks != 1 || !slices.Equal(res.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: claimedID}}), "unexpected result: %+v", res)
	testassert.NoErr(t, proj.readTx(t.Context(), func(r *board.ReadTx) error {
		if ok, err := r.TaskExists(safeID); err != nil || !ok {
			t.Fatalf("safe card %s missing", safeID)
		}
		if ok, err := r.TaskExists(claimedID); err != nil || ok {
			t.Fatalf("orphan-claimed card %s was copied", claimedID)
		}
		return nil
	}))
}

func TestBoardImportNegativeControls(t *testing.T) {
	t.Parallel()
	p := boardimport.Params{}
	initState := boardimport.Initial(p)

	if _, ok := boardimport.Step(initState, boardimport.AdmitMerge{HasConflicts: true, SkipConflicts: false}, p); ok {
		t.Fatal("AdmitMerge accepted conflicts with SkipConflicts=false")
	}
	if _, ok := boardimport.Step(initState, boardimport.AdmitMerge{HasConflicts: true, SkipConflicts: true}, p); !ok {
		t.Fatal("AdmitMerge refused conflicts with SkipConflicts=true")
	}

	nonOp, _ := boardimport.Step(initState, boardimport.PropagateShared{RecordSame: false, IsOperation: false, AnyOwnerBlocked: true, TargetInSource: true, TargetIdentical: false, TargetBlocked: false}, p)

	opRec, _ := boardimport.Step(initState, boardimport.PropagateShared{RecordSame: false, IsOperation: true, AnyOwnerBlocked: true, TargetInSource: true, TargetIdentical: false, TargetBlocked: false}, p)

	sameRec, _ := boardimport.Step(initState, boardimport.PropagateShared{RecordSame: true, IsOperation: false, AnyOwnerBlocked: true, TargetInSource: true, TargetIdentical: false, TargetBlocked: false}, p)
	testassert.False(t, !nonOp.Changed || !nonOp.CardBlocked, "non-operation non-same record failed to propagate: %+v", nonOp)
	testassert.False(t, opRec.Changed || opRec.CardBlocked || sameRec.Changed || sameRec.CardBlocked, "operation or same record erroneously propagated: op=%+v same=%+v", opRec, sameRec)

	direct, _ := boardimport.Step(initState, boardimport.PropagateDirectConflict{OwnerInSource: true, OwnerIdentical: true, OwnerBlocked: false}, p)
	testassert.False(t, !direct.CardIdentical || !direct.CardBlocked, "PropagateDirectConflict broke dual-flag semantics: %+v", direct)

	conflict, _ := boardimport.Step(initState, boardimport.CardConflict{Blocked: direct.CardBlocked, Identical: direct.CardIdentical}, p)
	sel, _ := boardimport.Step(initState, boardimport.SelectCard{Identical: direct.CardIdentical, Blocked: direct.CardBlocked}, p)
	testassert.False(t, conflict.CardIsConflict || sel.CardAction != boardimport.CardActionExisting || sel.KeepDefaulted, "dual-flag card misclassified: conflict=%+v select=%+v", conflict, sel)
}

func mustJSON(t *testing.T, v any) string {
	t.Helper()
	b, err := json.Marshal(v)
	testassert.NoErr(t, err)

	return string(b)
}

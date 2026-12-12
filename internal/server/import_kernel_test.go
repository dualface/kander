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

// TestBoardImportShellRefinesKernel checks that checkImportRecordLayout,
// empty-vs-merge mode selection, and planImportMerge match the generated
// boardimport kernel across accepted and refused transitions.
func TestBoardImportShellRefinesKernel(t *testing.T) {
	p := boardimport.Params{}
	initState := boardimport.Initial(p)

	t.Run("record-layout", func(t *testing.T) {
		serviceClaim, err := filepath.Rel("board", servicePath("claims", "20261210-a-task.json"))
		if err != nil {
			t.Fatal(err)
		}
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
			{"v2 service claim", filepath.ToSlash(serviceClaim), false, true, false},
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
		src := scanImportTestTree(t, source)

		// Empty target (with runtime cache only) chooses directCopy.
		_, projEmpty := setupEmptyProject(t)
		writeImportFixture(t, projEmpty.board, ".kander/caches/test/r.json", "{}")
		wantDirect, _ := boardimport.Step(initState, boardimport.ChooseImportMode{
			TargetHasEntries: false, TargetHasProblems: false, TargetHasPersistentRecord: false,
		}, p)
		planEmpty, err := projEmpty.planImportFiles(source, source, src, false, false)
		if err != nil {
			t.Fatal(err)
		}
		if (wantDirect.Mode == boardimport.ImportModeMerge) != planEmpty.merge {
			t.Fatalf("empty target: kernel mode=%v shell merge=%v", wantDirect.Mode, planEmpty.merge)
		}

		// Target with persistent .kander record (even zero cards) chooses merge.
		_, projRec := setupEmptyProject(t)
		writeImportFixture(t, projRec.board, ".kander/operations/committed/0000000000000001-op.json", `{"schema":1,"operation_id":"0000000000000001-op","phase":"committed"}`)
		wantMergeRec, _ := boardimport.Step(initState, boardimport.ChooseImportMode{
			TargetHasEntries: false, TargetHasProblems: false, TargetHasPersistentRecord: true,
		}, p)
		planRec, err := projRec.planImportFiles(source, source, src, false, false)
		if err != nil {
			t.Fatal(err)
		}
		if (wantMergeRec.Mode == boardimport.ImportModeMerge) != planRec.merge {
			t.Fatalf("persistent record target: kernel mode=%v shell merge=%v", wantMergeRec.Mode, planRec.merge)
		}

		// Target with existing card chooses merge.
		_, projCard := setupEmptyProject(t)
		addImportTask(t, projCard.board, "existing")
		wantMergeCard, _ := boardimport.Step(initState, boardimport.ChooseImportMode{
			TargetHasEntries: true, TargetHasProblems: false, TargetHasPersistentRecord: true,
		}, p)
		planCard, err := projCard.planImportFiles(source, source, src, false, false)
		if err != nil {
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
		src, dst := scanImportTestTree(t, source), scanImportTestTree(t, target)
		srcView, err := board.InspectImportCards(source)
		if err != nil {
			t.Fatal(err)
		}
		dstView, err := board.InspectImportCards(target)
		if err != nil {
			t.Fatal(err)
		}

		for _, skip := range []bool{false, true} {
			_, kernelAdmit := boardimport.Step(initState, boardimport.AdmitMerge{
				HasConflicts:  true,
				SkipConflicts: skip,
			}, p)
			plan, err := planImportMerge(source, target, src, dst, srcView, dstView, skip)
			if kernelAdmit && err != nil {
				t.Fatalf("skip=%v: kernel admitted but shell failed: %v", skip, err)
			}
			if !kernelAdmit && !api.IsCode(err, api.CodeBoardRejected) {
				t.Fatalf("skip=%v: kernel refused but shell returned %v", skip, err)
			}
			if kernelAdmit && plan.added != 1 {
				t.Fatalf("skip=%v: added=%d, want 1", skip, plan.added)
			}
		}
	})
}

// TestImportMergeMultiHopTransitiveClosure verifies >= 3 hops of non-operation
// shared-evidence blocking: A (direct conflict) -> review-plan -> B -> group ->
// C -> review-batch -> D, while independent card E is imported cleanly.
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

	// Hop 1: review-plan binds A and B.
	const planPath = ".kander/groups/00000000-review-archive-group/plans/plan-ab.json"
	writeImportFixture(t, source, planPath, mustJSON(t, map[string]any{"task_ids": []string{cardA, cardB}}))
	// Hop 2: group checkpoint binds B and C.
	const groupPath = ".kander/groups/20261210-hop-group/checkpoint.json"
	writeImportFixture(t, source, groupPath, mustJSON(t, map[string]any{"members": map[string]any{cardB: map[string]any{}, cardC: map[string]any{}}}))
	// Hop 3: review-batch binds C and D.
	const batchPath = ".kander/groups/00000000-review-archive-group/batches/batch-cd.json"
	writeImportFixture(t, source, batchPath, mustJSON(t, map[string]any{"task_ids": []string{cardC, cardD}}))

	s, err := Open(Options{DataDir: t.TempDir()})
	if err != nil {
		t.Fatal(err)
	}
	defer s.Close()
	proj, _ := importProject(t, s, target)
	before := scanImportTestTree(t, proj.board)

	// skipConflicts=false rejects the entire merge and preserves the target.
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
	if after := scanImportTestTree(t, proj.board); after.digest != before.digest {
		t.Fatal("strict rejection modified destination board")
	}

	// skipConflicts=true skips A, B, C, D and all three shared records, adding only E.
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
	after := scanImportTestTree(t, proj.board)
	assertOriginalImportFiles(t, before, after)
	if _, ok := after.sums["backlog/"+cardE+"/spec.md"]; !ok {
		t.Fatalf("clean card %s was not copied", cardE)
	}
	for _, excluded := range []string{
		planPath, groupPath, batchPath,
		"backlog/" + cardB + "/spec.md",
		"backlog/" + cardC + "/spec.md",
		"backlog/" + cardD + "/spec.md",
	} {
		if _, exists := after.sums[excluded]; exists {
			t.Errorf("blocked card or shared evidence was copied: %s", excluded)
		}
	}
}

// TestImportMergeIdenticalCardWithDifferentRecord verifies the dual-flag
// (identical && blocked) semantics: an identical card owning a different control
// record stays in ExistingTasks (not a task conflict), still propagates blocking
// across non-operation shared records to non-identical peers, and has none of its
// non-operation records copied.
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
	before := scanImportTestTree(t, proj.board)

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
	after := scanImportTestTree(t, proj.board)
	assertOriginalImportFiles(t, before, after)
	if _, ok := after.sums["backlog/"+cardW+"/spec.md"]; !ok {
		t.Fatalf("clean card %s missing", cardW)
	}
	for _, excluded := range []string{sharedPlan, onlyUDispatch, "backlog/" + cardV + "/spec.md"} {
		if _, exists := after.sums[excluded]; exists {
			t.Errorf("blocked evidence or peer card was copied: %s", excluded)
		}
	}
}

// TestImportMergeOperationRecordAndUnownedRetention verifies that committed
// operation records do not propagate blocking across conflicted cards, are
// copied only when at least one owner is added (or all owners are absent from
// both boards), and unowned records are retained.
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
	before := scanImportTestTree(t, proj.board)

	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	if err != nil {
		t.Fatalf("merge failed: %v", err)
	}
	if res.AddedTasks != 1 || !slices.Equal(res.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: cardA}}) {
		t.Fatalf("unexpected merge result: %+v", res)
	}
	after := scanImportTestTree(t, proj.board)
	assertOriginalImportFiles(t, before, after)
	for _, want := range []string{"backlog/" + cardB + "/spec.md", opSharedAB, opUnowned, opRemovedCard} {
		if _, ok := after.sums[want]; !ok {
			t.Errorf("expected file was not copied: %s", want)
		}
	}
	if _, exists := after.sums[opOnlyBlocked]; exists {
		t.Errorf("operation owned only by skipped card was copied: %s", opOnlyBlocked)
	}
}

// TestImportMergeOrphanTargetClaimBlocksIncomingCard verifies that a target
// service claim cursor with no corresponding card blocks an incoming card of
// the same ID.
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
	claimRel := strings.TrimPrefix(filepath.ToSlash(servicePath("claims", claimedID+".json")), "board/")
	writeImportFixture(t, proj.board, claimRel, `{"generation":3}`)
	before := scanImportTestTree(t, proj.board)

	// Strict mode rejects and leaves target intact.
	_, err = s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: false}, nil)
	if !api.IsCode(err, api.CodeBoardRejected) || !strings.Contains(err.Error(), claimedID) {
		t.Fatalf("orphan claim strict rejection: %v", err)
	}
	if after := scanImportTestTree(t, proj.board); after.digest != before.digest {
		t.Fatal("strict rejection modified destination")
	}

	// Skip-conflicts mode skips the claimed ID and imports only safeID.
	res, err := s.importV1Board(t.Context(), api.ImportRequest{Project: "demo", From: source, SkipConflicts: true}, nil)
	if err != nil {
		t.Fatalf("skipConflicts merge failed: %v", err)
	}
	if res.AddedTasks != 1 || !slices.Equal(res.SkippedConflicts, []api.ImportConflict{{Kind: "task", ID: claimedID}}) {
		t.Fatalf("unexpected result: %+v", res)
	}
	after := scanImportTestTree(t, proj.board)
	assertOriginalImportFiles(t, before, after)
	if _, ok := after.sums["backlog/"+safeID+"/spec.md"]; !ok {
		t.Fatalf("safe card %s missing", safeID)
	}
	if _, exists := after.sums["backlog/"+claimedID+"/spec.md"]; exists {
		t.Fatalf("orphan-claimed card %s was copied", claimedID)
	}
}

// TestBoardImportNegativeControls confirms that flipping kernel guards produces
// detectable opposite outcomes so tests are not vacuously green.
func TestBoardImportNegativeControls(t *testing.T) {
	p := boardimport.Params{}
	initState := boardimport.Initial(p)

	// 1. Strict AdmitMerge guard must reject when HasConflicts=true, SkipConflicts=false.
	if _, ok := boardimport.Step(initState, boardimport.AdmitMerge{HasConflicts: true, SkipConflicts: false}, p); ok {
		t.Fatal("AdmitMerge accepted conflicts with SkipConflicts=false")
	}
	if _, ok := boardimport.Step(initState, boardimport.AdmitMerge{HasConflicts: true, SkipConflicts: true}, p); !ok {
		t.Fatal("AdmitMerge refused conflicts with SkipConflicts=true")
	}

	// 2. PropagateShared sensitivity to IsOperation and RecordSame guards.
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

	// 3. PropagateDirectConflict must preserve OwnerIdentical=true while setting CardBlocked=true.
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

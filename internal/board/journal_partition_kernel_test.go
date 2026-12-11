package board

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/journaldecode"
	"github.com/dualface/kander/v2/internal/statemachine/journalpartition"
)

func requireBoardErrorCode(t *testing.T, err error, code string) {
	t.Helper()
	var berr *Error
	if !errors.As(err, &berr) || berr.Code != code {
		t.Fatalf("got error %v, want board error code %q", err, code)
	}
}

func TestJournalDecodeRefinesKernel(t *testing.T) {
	t.Run("entry_classify", func(t *testing.T) {
		root := tempBoard(t)
		if err := ensureControl(root); err != nil {
			t.Fatal(err)
		}
		// Valid record in root + atomic temp remnant + partition dirs ("pending", "committed").
		if err := writeJSON(root, control(root, "operations", "op1.json"), OperationRecord{Schema: 1, ID: "op1", Phase: "committed"}, false); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(control(root, "operations", ".op1.json.123.456.tmp"), []byte("tmp"), 0o600); err != nil {
			t.Fatal(err)
		}
		if err := writeJSON(root, control(root, "operations", "pending", "op2.json"), OperationRecord{Schema: 1, ID: "op2", Phase: "prepared"}, false); err != nil {
			t.Fatal(err)
		}
		files, err := journalFilesIn(root, "", "pending", "committed")
		if err != nil {
			t.Fatalf("valid journal layout refused: %v", err)
		}
		if len(files) != 2 {
			t.Fatalf("got %d files (%+v), want 2", len(files), files)
		}
		// Confirm kernel agrees on root partition dir, temp file, and regular valid files.
		if got := journalDecodeAction(journaldecode.EntryClassify{InRoot: true, IsPartitionDir: true}); got != journaldecode.EntryActionSkipPartitionDir {
			t.Fatalf("root partition dir: got %v, want SkipPartitionDir", got)
		}
		if got := journalDecodeAction(journaldecode.EntryClassify{InRoot: false, IsPartitionDir: true}); got != journaldecode.EntryActionRejectInvalid {
			t.Fatalf("non-root partition dir: got %v, want RejectInvalid", got)
		}
		if got := journalDecodeAction(journaldecode.EntryClassify{IsRegularFile: true, IsTempFile: true}); got != journaldecode.EntryActionSkipTemp {
			t.Fatalf("temp file: got %v, want SkipTemp", got)
		}

		// Subdirectory named "pending" inside pending/ must be rejected (inRoot = false).
		subDir := control(root, "operations", "pending", "pending")
		if err := os.Mkdir(subDir, 0o700); err != nil {
			t.Fatal(err)
		}
		_, err = journalFilesIn(root, "pending")
		requireBoardErrorCode(t, err, "board.transaction_invalid")
		if err := os.Remove(subDir); err != nil {
			t.Fatal(err)
		}

		// Case-insensitive duplicate across partitions must be rejected.
		dupPath := control(root, "operations", "committed", "OP1.json")
		if err := writeJSON(root, dupPath, OperationRecord{Schema: 1, ID: "OP1", Phase: "committed"}, false); err != nil {
			t.Fatal(err)
		}
		if got := journalDecodeAction(journaldecode.EntryClassify{IsRegularFile: true, NameValid: true, Duplicate: true}); got != journaldecode.EntryActionRejectInvalid {
			t.Fatalf("duplicate entry kernel: got %v, want RejectInvalid", got)
		}
		_, err = journalFilesIn(root, "", "pending", "committed")
		requireBoardErrorCode(t, err, "board.transaction_invalid")
	})

	t.Run("decode_record", func(t *testing.T) {
		cases := []struct {
			name      string
			data      string
			file      journalFile
			wantAllow bool
			ev        journaldecode.DecodeRecord
		}{
			{
				name:      "valid_pending_prepared",
				data:      `{"schema":1,"operation_id":"op1","phase":"prepared"}`,
				file:      journalFile{name: "op1.json", partition: "pending"},
				wantAllow: true,
				ev:        journaldecode.DecodeRecord{SchemaOk: true, NameMatches: true, Phase: journaldecode.RecordPhasePrepared, Partition: journaldecode.PartitionKindPending},
			},
			{
				name:      "valid_committed_committed",
				data:      `{"schema":1,"operation_id":"op1","phase":"committed"}`,
				file:      journalFile{name: "op1.json", partition: "committed"},
				wantAllow: true,
				ev:        journaldecode.DecodeRecord{SchemaOk: true, NameMatches: true, Phase: journaldecode.RecordPhaseCommitted, Partition: journaldecode.PartitionKindCommitted},
			},
			{
				name:      "reject_committed_partition_with_prepared_phase",
				data:      `{"schema":1,"operation_id":"op1","phase":"prepared"}`,
				file:      journalFile{name: "op1.json", partition: "committed"},
				wantAllow: false,
				ev:        journaldecode.DecodeRecord{SchemaOk: true, NameMatches: true, Phase: journaldecode.RecordPhasePrepared, Partition: journaldecode.PartitionKindCommitted},
			},
			{
				name:      "reject_bad_schema",
				data:      `{"schema":2,"operation_id":"op1","phase":"committed"}`,
				file:      journalFile{name: "op1.json", partition: "committed"},
				wantAllow: false,
				ev:        journaldecode.DecodeRecord{SchemaOk: false, NameMatches: true, Phase: journaldecode.RecordPhaseCommitted, Partition: journaldecode.PartitionKindCommitted},
			},
			{
				name:      "reject_name_mismatch",
				data:      `{"schema":1,"operation_id":"other","phase":"committed"}`,
				file:      journalFile{name: "op1.json", partition: "pending"},
				wantAllow: false,
				ev:        journaldecode.DecodeRecord{SchemaOk: true, NameMatches: false, Phase: journaldecode.RecordPhaseCommitted, Partition: journaldecode.PartitionKindPending},
			},
			{
				name:      "reject_unknown_phase",
				data:      `{"schema":1,"operation_id":"op1","phase":"staged"}`,
				file:      journalFile{name: "op1.json", partition: "pending"},
				wantAllow: false,
				ev:        journaldecode.DecodeRecord{SchemaOk: true, NameMatches: true, Phase: journaldecode.RecordPhaseOther, Partition: journaldecode.PartitionKindPending},
			},
		}
		for _, tc := range cases {
			t.Run(tc.name, func(t *testing.T) {
				kernelAllow := journalDecodeAction(tc.ev) == journaldecode.EntryActionAllow
				if kernelAllow != tc.wantAllow {
					t.Fatalf("kernel verdict=%v, want %v", kernelAllow, tc.wantAllow)
				}
				_, err := decodeJournalRecord([]byte(tc.data), tc.file)
				if tc.wantAllow && err != nil {
					t.Fatalf("unexpected error: %v", err)
				}
				if !tc.wantAllow {
					requireBoardErrorCode(t, err, "board.transaction_invalid")
				}
			})
		}
	})
}

func TestJournalPartitionCommitAndPendingRefinement(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "jp-two-step", false)
	updated := s.Text + "\nUpdated body.\n"
	opID := "op-two-step-01"
	before := s.Text
	rec := OperationRecord{
		Schema:    1,
		ID:        opID,
		Phase:     "prepared",
		Revisions: map[string]uint64{s.Entry.TaskID: s.Revision + 1},
		Files:     []FileChange{{Path: filepath.ToSlash(filepath.Join(s.Entry.State, s.Entry.TaskID, "spec.md")), Before: &before, After: updated}},
	}
	pendingPath := control(root, "operations", "pending", opID+".json")
	if err := writeOperation(root, pendingPath, rec, false); err != nil {
		t.Fatal(err)
	}

	// Step 1: Prepared in pending/ -> Prepared bucket, RequirePublishedOperation refuses.
	st0, ok := journalSlotState("pending", "prepared", false)
	if !ok || journalpartition.ClassifyPending(st0, journalpartition.Params{}) != journalpartition.PendingKindPrepared {
		t.Fatalf("prepared projection mismatch: %+v %v", st0, ok)
	}
	if journalpartition.PublishedVisible(st0, journalpartition.Params{}) {
		t.Fatal("prepared record must not be publishedVisible")
	}
	ops, err := PendingOperationIDs(root)
	if err != nil || !slices.Equal(ops.Prepared, []string{opID}) || len(ops.Unpartitioned) != 0 {
		t.Fatalf("prepared PendingOperationIDs=%+v err=%v", ops, err)
	}
	requireBoardErrorCode(t, RequirePublishedOperation(root, opID), "board.transaction_pending")

	// Step 2: Interrupt right at journal-committed-phase (before rename to committed/).
	stopErr := errors.New("crash after markCommitted")
	err = applyRecordWithCheckpoint(root, pendingPath, &rec, func(stage string) error {
		if stage == "journal-committed-phase" {
			return stopErr
		}
		return nil
	})
	if !errors.Is(err, stopErr) {
		t.Fatalf("expected checkpoint stop, got %v", err)
	}
	st1, ok := journalpartition.Step(st0, journalpartition.MarkCommitted{}, journalpartition.Params{})
	if !ok || st1.Slot != journalpartition.SlotPendingCommitted || !st1.Published {
		t.Fatalf("kernel MarkCommitted mismatch: %+v %v", st1, ok)
	}
	if journalpartition.ClassifyPending(st1, journalpartition.Params{}) != journalpartition.PendingKindUnpartitioned {
		t.Fatalf("expected PendingKindUnpartitioned for %+v", st1)
	}
	ops, err = PendingOperationIDs(root)
	if err != nil || len(ops.Prepared) != 0 || !slices.Equal(ops.Unpartitioned, []string{opID}) {
		t.Fatalf("unpartitioned PendingOperationIDs=%+v err=%v", ops, err)
	}
	if err := RequirePublishedOperation(root, opID); err != nil {
		t.Fatalf("committed record in pending/ must be visible to RequirePublishedOperation: %v", err)
	}

	// Step 3: Legacy records in root operations/: prepared -> Prepared, committed -> None.
	legPrep := OperationRecord{Schema: 1, ID: "legacy-prep", Phase: "prepared"}
	legComm := OperationRecord{Schema: 1, ID: "legacy-comm", Phase: "committed"}
	if err := writeJSON(root, control(root, "operations", legPrep.ID+".json"), legPrep, false); err != nil {
		t.Fatal(err)
	}
	if err := writeJSON(root, control(root, "operations", legComm.ID+".json"), legComm, false); err != nil {
		t.Fatal(err)
	}
	ops, err = PendingOperationIDs(root)
	if err != nil {
		t.Fatal(err)
	}
	if !slices.Equal(ops.Prepared, []string{"legacy-prep"}) || !slices.Equal(ops.Unpartitioned, []string{opID}) {
		t.Fatalf("mixed PendingOperationIDs=%+v, want Prepared=[legacy-prep] Unpartitioned=[%s]", ops, opID)
	}
	legCommState, _ := journalSlotState("", "committed", false)
	if journalpartition.ClassifyPending(legCommState, journalpartition.Params{}) != journalpartition.PendingKindNone {
		t.Fatalf("legacyCommitted must classify as PendingKindNone")
	}

	// Step 4: Partitioning finishes rename to committed/, matching kernel PartitionMove.
	records, err := operationRecords(root)
	if err != nil {
		t.Fatal(err)
	}
	if err := partitionJournal(root, records, InitOptions{Maintenance: true}); err != nil {
		t.Fatalf("partitionJournal failed: %v", err)
	}
	st2, ok := journalpartition.Step(st1, journalpartition.PartitionMove{}, journalpartition.Params{})
	if !ok || st2.Slot != journalpartition.SlotCommitted {
		t.Fatalf("kernel PartitionMove mismatch: %+v %v", st2, ok)
	}
	if exists, err := fs.RegularFileExists(root, control(root, "operations", "committed", opID+".json")); err != nil || !exists {
		t.Fatalf("expected %s in committed/: exists=%v err=%v", opID, exists, err)
	}
	if err := RequirePublishedOperation(root, opID); err != nil {
		t.Fatalf("absent pending file after partition must pass RequirePublishedOperation: %v", err)
	}

	// Step 5: Fail-closed checks on RequirePublishedOperation (bad ID and corrupt pending JSON).
	requireBoardErrorCode(t, RequirePublishedOperation(root, "../escape"), "board.transaction_invalid")
	corruptID := "corrupt-op"
	if err := os.WriteFile(control(root, "operations", "pending", corruptID+".json"), []byte("{not json"), 0o600); err != nil {
		t.Fatal(err)
	}
	if err := RequirePublishedOperation(root, corruptID); err == nil {
		t.Fatal("corrupt pending journal file must fail closed")
	}
}

func TestJournalPartitionMaintenanceWindowAndZeroMoves(t *testing.T) {
	t.Run("legacy_blocked_with_active_cards_performs_zero_moves", func(t *testing.T) {
		root := tempBoard(t)
		card := transactionCard(t, root, "active-card", false)
		updateSnapshot(t, root, card, readyText(card))
		card = transactionSnapshot(t, root, card.Entry.TaskID)
		e, err := MoveEntry(card.Entry, root, "todo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := MoveEntry(e, root, "working"); err != nil {
			t.Fatal(err)
		}
		oldPrep := control(root, "operations", "legacy-a.json")
		oldComm := control(root, "operations", "legacy-b.json")
		prepBytes := []byte("{\"schema\":1,\"operation_id\":\"legacy-a\",\"phase\":\"prepared\"}\n")
		commBytes := []byte("{\"schema\":1,\"operation_id\":\"legacy-b\",\"phase\":\"committed\"}\n")
		if err := os.WriteFile(oldPrep, prepBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(oldComm, commBytes, 0o600); err != nil {
			t.Fatal(err)
		}
		records, err := operationRecords(root)
		if err != nil {
			t.Fatal(err)
		}

		// Kernel refuses legacy partition when maintenance=false and activeCards=true.
		legState, _ := journalSlotState("", "prepared", false)
		if _, allowed := journalpartition.Step(legState, journalpartition.PartitionWindowAllowed{Maintenance: false, ActiveCards: true}, journalpartition.Params{}); allowed {
			t.Fatal("kernel must refuse legacy partition without maintenance window")
		}

		err = partitionJournal(root, records, InitOptions{Maintenance: false})
		requireBoardErrorCode(t, err, "board.migration_maintenance")

		// Zero moves: both legacy files remain intact in root operations/.
		if got, err := os.ReadFile(oldPrep); err != nil || string(got) != string(prepBytes) {
			t.Fatalf("legacy prepared moved or altered on refusal: err=%v", err)
		}
		if got, err := os.ReadFile(oldComm); err != nil || string(got) != string(commBytes) {
			t.Fatalf("legacy committed moved or altered on refusal: err=%v", err)
		}
		if exists, _ := fs.RegularFileExists(root, control(root, "operations", "pending", "legacy-a.json")); exists {
			t.Fatal("legacy-a must not exist in pending/ after refused partition")
		}

		// With maintenance=true, kernel allows and partitionJournal moves both records.
		if _, allowed := journalpartition.Step(legState, journalpartition.PartitionWindowAllowed{Maintenance: true, ActiveCards: true}, journalpartition.Params{}); !allowed {
			t.Fatal("kernel must allow legacy partition with maintenance=true")
		}
		if err := partitionJournal(root, records, InitOptions{Maintenance: true}); err != nil {
			t.Fatalf("maintenance partition failed: %v", err)
		}
		if exists, _ := fs.RegularFileExists(root, control(root, "operations", "pending", "legacy-a.json")); !exists {
			t.Fatal("legacy-a not moved to pending/")
		}
		if exists, _ := fs.RegularFileExists(root, control(root, "operations", "committed", "legacy-b.json")); !exists {
			t.Fatal("legacy-b not moved to committed/")
		}
	})

	t.Run("unpartitioned_only_partitions_without_maintenance_or_scan", func(t *testing.T) {
		root := tempBoard(t)
		card := transactionCard(t, root, "active-unpart", false)
		updateSnapshot(t, root, card, readyText(card))
		card = transactionSnapshot(t, root, card.Entry.TaskID)
		e, err := MoveEntry(card.Entry, root, "todo")
		if err != nil {
			t.Fatal(err)
		}
		if _, err := MoveEntry(e, root, "working"); err != nil {
			t.Fatal(err)
		}
		unpartRec := OperationRecord{Schema: 1, ID: "unpart-only", Phase: "committed"}
		if err := writeJSON(root, control(root, "operations", "pending", "unpart-only.json"), unpartRec, false); err != nil {
			t.Fatal(err)
		}
		records, err := operationRecords(root)
		if err != nil {
			t.Fatal(err)
		}
		// Kernel allows PendingCommitted even with Maintenance=false and ActiveCards=true.
		st, _ := journalSlotState("pending", "committed", false)
		if _, allowed := journalpartition.Step(st, journalpartition.PartitionWindowAllowed{Maintenance: false, ActiveCards: true}, journalpartition.Params{}); !allowed {
			t.Fatal("kernel must allow pendingCommitted partition without maintenance window")
		}
		if err := partitionJournal(root, records, InitOptions{Maintenance: false}); err != nil {
			t.Fatalf("unpartitioned-only partition failed: %v", err)
		}
		if exists, _ := fs.RegularFileExists(root, control(root, "operations", "committed", "unpart-only.json")); !exists {
			t.Fatal("unpart-only was not moved to committed/")
		}
	})
}

func TestJournalRetentionAndMigrationPinningRefinesKernel(t *testing.T) {
	root := tempBoard(t)
	if err := ensureControl(root); err != nil {
		t.Fatal(err)
	}
	const total = committedJournalRetention + 5
	for i := range total {
		name := fmt.Sprintf("hist-%04d", i)
		path := control(root, "operations", "committed", name+".json")
		if err := writeJSON(root, path, OperationRecord{Schema: 1, ID: name, Phase: "committed"}, false); err != nil {
			t.Fatal(err)
		}
		stamp := time.Unix(2000+int64(i), 0)
		if err := os.Chtimes(path, stamp, stamp); err != nil {
			t.Fatal(err)
		}
	}
	// Pin the oldest record via control/migrations/hist-0000/.
	pinnedID := "hist-0000"
	if err := os.MkdirAll(control(root, "migrations", pinnedID), 0o700); err != nil {
		t.Fatal(err)
	}

	var pruned int
	err := withJournalLock(root, false, func() error {
		return pruneCommitted(root, func(stage string) error {
			if stage == "journal-pruned" {
				pruned++
			}
			return nil
		})
	})
	if err != nil {
		t.Fatalf("pruneCommitted failed: %v", err)
	}
	if pruned != 4 {
		t.Fatalf("pruned %d files, want 4 (5 past retention minus 1 pinned)", pruned)
	}
	// Compare every record's disk outcome against journalpartition.Prune.
	for i := range total {
		name := fmt.Sprintf("hist-%04d", i)
		// Descending order index: newest (total-1) is rank 0, oldest (0) is rank total-1.
		rank := (total - 1) - i
		pinned := name == pinnedID
		st := journalpartition.State{
			Slot:            journalpartition.SlotCommitted,
			StagedMigration: pinned,
			Published:       true,
		}
		_, kernelPrunes := journalpartition.Step(
			st,
			journalpartition.Prune{StagingValid: true, WithinRetention: rank < committedJournalRetention},
			journalpartition.Params{},
		)
		exists, err := fs.RegularFileExists(root, control(root, "operations", "committed", name+".json"))
		if err != nil {
			t.Fatal(err)
		}
		if exists == kernelPrunes {
			t.Fatalf("record %s (rank=%d pinned=%v): exists=%v, kernelPrunes=%v", name, rank, pinned, exists, kernelPrunes)
		}
	}

	// Negative control 1: corrupt control/migrations/ (regular file) fails closed with zero deletions.
	if err := os.WriteFile(control(root, "migrations", "corrupt-file"), []byte("bad"), 0o600); err != nil {
		t.Fatal(err)
	}
	// Add an extra old unpinned file to ensure zero deletions occur when staging is invalid.
	extra := control(root, "operations", "committed", "hist-0001.json")
	if err := writeJSON(root, extra, OperationRecord{Schema: 1, ID: "hist-0001", Phase: "committed"}, false); err != nil {
		t.Fatal(err)
	}
	stamp := time.Unix(1500, 0)
	if err := os.Chtimes(extra, stamp, stamp); err != nil {
		t.Fatal(err)
	}
	err = withJournalLock(root, false, func() error {
		return pruneCommitted(root, func(string) error { return nil })
	})
	requireBoardErrorCode(t, err, "board.transaction_invalid")
	if exists, _ := fs.RegularFileExists(root, extra); !exists {
		t.Fatal("invalid migration staging deleted a committed journal record")
	}

	// Negative control 2: dropping StagedMigration pin allows pruning whereas pinned state refuses.
	pinnedState := journalpartition.State{Slot: journalpartition.SlotCommitted, StagedMigration: true, Published: true}
	unpinnedState := journalpartition.State{Slot: journalpartition.SlotCommitted, StagedMigration: false, Published: true}
	if _, ok := journalpartition.Step(pinnedState, journalpartition.Prune{StagingValid: true, WithinRetention: false}, journalpartition.Params{}); ok {
		t.Fatal("pinned state must refuse Prune")
	}
	if next, ok := journalpartition.Step(unpinnedState, journalpartition.Prune{StagingValid: true, WithinRetention: false}, journalpartition.Params{}); !ok || next.Slot != journalpartition.SlotPruned {
		t.Fatalf("unpinned state should accept Prune -> SlotPruned, got %+v %v", next, ok)
	}

	// Negative control 3 (production-path bypass detection): overriding journalPartitionStep to
	// bypass NameValid / StagingValid refusals causes production RequirePublishedOperation and
	// pruneCommitted to accept the invalid ID and delete the committed record respectively,
	// proving both rejection branches are actively controlled by the kernel verdict.
	t.Run("production_bypass_detection", func(t *testing.T) {
		origStep := journalPartitionStep
		t.Cleanup(func() { journalPartitionStep = origStep })

		// 3a. Bad operation ID with real kernel refuses before disk access; bypassed kernel accepts.
		requireBoardErrorCode(t, RequirePublishedOperation(root, "bad id"), "board.transaction_invalid")
		journalPartitionStep = func(s journalpartition.State, ev journalpartition.Event, p journalpartition.Params) (journalpartition.State, bool) {
			if _, isReq := ev.(journalpartition.RequirePublished); isReq {
				return s, true
			}
			return origStep(s, ev, p)
		}
		if err := RequirePublishedOperation(root, "bad id"); err != nil {
			t.Fatalf("bypassed RequirePublished guard must be observable (expected nil, got %v)", err)
		}

		// 3b. Invalid staging entry with bypassed Prune guard erroneously deletes hist-0001.json.
		journalPartitionStep = func(s journalpartition.State, ev journalpartition.Event, p journalpartition.Params) (journalpartition.State, bool) {
			if pr, isPrune := ev.(journalpartition.Prune); isPrune && !pr.StagingValid {
				pr.StagingValid = true
				return origStep(s, pr, p)
			}
			return origStep(s, ev, p)
		}
		err = withJournalLock(root, false, func() error {
			return pruneCommitted(root, func(string) error { return nil })
		})
		if err != nil {
			t.Fatalf("bypassed Prune StagingValid guard returned unexpected error: %v", err)
		}
		if exists, _ := fs.RegularFileExists(root, extra); exists {
			t.Fatal("bypassed Prune StagingValid guard did not delete extra record; shell was not driven by kernel")
		}
	})
}

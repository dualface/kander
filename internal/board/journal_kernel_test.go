package board

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/statemachine/journaldecode"
	"github.com/dualface/kander/v2/internal/statemachine/journalpartition"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func requireBoardErrorCode(t *testing.T, err error, code string) {
	t.Helper()
	var berr *Error
	testassert.False(t, !errors.As(err, &berr) || berr.Code != code, "got error %v, want board error code %q", err, code)
}

func TestJournalDecodeRefinesKernel(t *testing.T) {
	t.Run("entry_classify", func(t *testing.T) {
		root := tempBoard(t)
		testassert.NoErr(t, ensureControl(root))
		testassert.NoErr(t, // Valid record in root + atomic temp remnant + partition dirs ("pending", "committed").
			writeJSON(root, control(root, "operations", "op1.json"), OperationRecord{Schema: 1, ID: "op1", Phase: "committed"}, false))
		testassert.NoErr(t, os.WriteFile(control(root, "operations", ".op1.json.123.456.tmp"), []byte("tmp"), 0o600))
		testassert.NoErr(t, writeJSON(root, control(root, "operations", "pending", "op2.json"), OperationRecord{Schema: 1, ID: "op2", Phase: "prepared"}, false))
		files, err := journalFilesIn(root, "", "pending", "committed")
		testassert.NoErr(t, err, "valid journal layout refused")
		if len(files) != 2 {
			t.Fatalf("got %d files (%+v), want 2", len(files), files)
		}
		// Confirm kernel agrees on root partition dir, temp file, and regular valid files.
		testassert.Eq(t, journalDecodeAction(journaldecode.EntryClassify{InRoot: true, IsPartitionDir: true}), journaldecode.EntryActionSkipPartitionDir, "root partition dir")
		testassert.Eq(t, journalDecodeAction(journaldecode.EntryClassify{InRoot: false, IsPartitionDir: true}), journaldecode.EntryActionRejectInvalid, "non-root partition dir")
		testassert.Eq(t, journalDecodeAction(journaldecode.EntryClassify{IsRegularFile: true, IsTempFile: true}), journaldecode.EntryActionSkipTemp, "temp file")

		// Subdirectory named "pending" inside pending/ must be rejected (inRoot = false).
		subDir := control(root, "operations", "pending", "pending")
		testassert.NoErr(t, os.Mkdir(subDir, 0o700))
		_, err = journalFilesIn(root, "pending")
		requireBoardErrorCode(t, err, "board.transaction_invalid")
		testassert.NoErr(t, os.Remove(subDir))

		// Case-insensitive duplicate across partitions must be rejected.
		dupPath := control(root, "operations", "committed", "OP1.json")
		testassert.NoErr(t, writeJSON(root, dupPath, OperationRecord{Schema: 1, ID: "OP1", Phase: "committed"}, false))
		testassert.Eq(t, journalDecodeAction(journaldecode.EntryClassify{IsRegularFile: true, NameValid: true, Duplicate: true}), journaldecode.EntryActionRejectInvalid, "duplicate entry kernel")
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
				testassert.Eq(t, kernelAllow, tc.wantAllow, "kernel verdict=%v, want %v", kernelAllow, tc.wantAllow)
				_, err := decodeJournalRecord([]byte(tc.data), tc.file)
				testassert.False(t, tc.wantAllow && err != nil, "unexpected error: %v", err)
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
		Files:     []FileChange{{Path: filepath.Join(s.Entry.State, s.Entry.TaskID, "spec.md"), Before: &before, After: updated}},
	}
	pendingPath := control(root, "operations", "pending", opID+".json")
	testassert.NoErr(t, writeOperation(root, pendingPath, rec, false))

	// Step 1: Prepared in pending/ -> Prepared bucket, RequirePublishedOperation refuses.
	st0, ok := journalSlotState("pending", "prepared", false)
	testassert.False(t, !ok || journalpartition.ClassifyPending(st0, journalpartition.Params{}) != journalpartition.PendingKindPrepared, "prepared projection mismatch: %+v %v", st0, ok)
	testassert.False(t, journalpartition.PublishedVisible(st0, journalpartition.Params{}), "prepared record must not be publishedVisible")
	ops, err := PendingOperationIDs(root)
	testassert.False(t, err != nil || !slices.Equal(ops.Prepared, []string{opID}) || len(ops.Unpartitioned) != 0, "prepared PendingOperationIDs=%+v err=%v", ops, err)
	requireBoardErrorCode(t, RequirePublishedOperation(root, opID), "board.transaction_pending")

	// Step 2: Interrupt right at journal-committed-phase (before rename to committed/).
	stopErr := errors.New("crash after markCommitted")
	err = applyRecordWithCheckpoint(root, pendingPath, &rec, func(stage string) error {
		if stage == "journal-committed-phase" {
			return stopErr
		}
		return nil
	})
	testassert.ErrIs(t, err, stopErr, "expected checkpoint stop")
	st1, ok := journalpartition.Step(st0, journalpartition.MarkCommitted{}, journalpartition.Params{})
	testassert.False(t, !ok || st1.Slot != journalpartition.SlotPendingCommitted || !st1.Published, "kernel MarkCommitted mismatch: %+v %v", st1, ok)
	testassert.Eq(t, journalpartition.ClassifyPending(st1, journalpartition.Params{}), journalpartition.PendingKindUnpartitioned, "expected PendingKindUnpartitioned for %+v", st1)
	ops, err = PendingOperationIDs(root)
	testassert.False(t, err != nil || len(ops.Prepared) != 0 || !slices.Equal(ops.Unpartitioned, []string{opID}), "unpartitioned PendingOperationIDs=%+v err=%v", ops, err)
	testassert.NoErr(t, RequirePublishedOperation(root, opID), "committed record in pending/ must be visible to RequirePublishedOperation")

	// Step 3: Legacy records in root operations/: prepared -> Prepared, committed -> None.
	legPrep := OperationRecord{Schema: 1, ID: "legacy-prep", Phase: "prepared"}
	legComm := OperationRecord{Schema: 1, ID: "legacy-comm", Phase: "committed"}
	testassert.NoErr(t, writeJSON(root, control(root, "operations", legPrep.ID+".json"), legPrep, false))
	testassert.NoErr(t, writeJSON(root, control(root, "operations", legComm.ID+".json"), legComm, false))
	ops, err = PendingOperationIDs(root)
	testassert.NoErr(t, err)
	testassert.False(t, !slices.Equal(ops.Prepared, []string{"legacy-prep"}) || !slices.Equal(ops.Unpartitioned, []string{opID}), "mixed PendingOperationIDs=%+v, want Prepared=[legacy-prep] Unpartitioned=[%s]", ops, opID)
	legCommState, _ := journalSlotState("", "committed", false)
	testassert.Eq(t, journalpartition.ClassifyPending(legCommState, journalpartition.Params{}), journalpartition.PendingKindNone, "legacyCommitted must classify as PendingKindNone")

	// Step 4: Partitioning finishes rename to committed/, matching kernel PartitionMove.
	records, err := operationRecords(root)
	testassert.NoErr(t, err)
	testassert.NoErr(t, partitionJournal(root, records, InitOptions{Maintenance: true}), "partitionJournal")
	st2, ok := journalpartition.Step(st1, journalpartition.PartitionMove{}, journalpartition.Params{})
	testassert.False(t, !ok || st2.Slot != journalpartition.SlotCommitted, "kernel PartitionMove mismatch: %+v %v", st2, ok)
	if exists, err := fs.RegularFileExists(root, control(root, "operations", "committed", opID+".json")); err != nil || !exists {
		t.Fatalf("expected %s in committed/: exists=%v err=%v", opID, exists, err)
	}
	testassert.NoErr(t, RequirePublishedOperation(root, opID), "absent pending file after partition must pass RequirePublishedOperation")

	// Step 5: Fail-closed checks on RequirePublishedOperation (bad ID and corrupt pending JSON).
	requireBoardErrorCode(t, RequirePublishedOperation(root, "../escape"), "board.transaction_invalid")
	corruptID := "corrupt-op"
	testassert.NoErr(t, os.WriteFile(control(root, "operations", "pending", corruptID+".json"), []byte("{not json"), 0o600))
	testassert.Err(t, RequirePublishedOperation(root, corruptID), "corrupt pending journal file must fail closed")
}

func TestJournalPartitionMaintenanceWindowAndZeroMoves(t *testing.T) {
	t.Run("legacy_blocked_with_active_cards_performs_zero_moves", func(t *testing.T) {
		root := tempBoard(t)
		card := transactionCard(t, root, "active-card", false)
		updateSnapshot(t, root, card, readyText(card))
		card = transactionSnapshot(t, root, card.Entry.TaskID)
		e, err := MoveEntry(card.Entry, root, "todo")
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(MoveEntry(e, root, "working")))
		oldPrep := control(root, "operations", "legacy-a.json")
		oldComm := control(root, "operations", "legacy-b.json")
		prepBytes := []byte("{\"schema\":1,\"operation_id\":\"legacy-a\",\"phase\":\"prepared\"}\n")
		commBytes := []byte("{\"schema\":1,\"operation_id\":\"legacy-b\",\"phase\":\"committed\"}\n")
		testassert.NoErr(t, os.WriteFile(oldPrep, prepBytes, 0o600))
		testassert.NoErr(t, os.WriteFile(oldComm, commBytes, 0o600))
		records, err := operationRecords(root)
		testassert.NoErr(t, err)

		// Kernel refuses legacy partition when maintenance=false and activeCards=true.
		legState, _ := journalSlotState("", "prepared", false)
		testassert.False(t, testassert.OkOf(journalpartition.Step(legState, journalpartition.PartitionWindowAllowed{Maintenance: false, ActiveCards: true}, journalpartition.Params{})), "kernel must refuse legacy partition without maintenance window")

		err = partitionJournal(root, records, InitOptions{Maintenance: false})
		requireBoardErrorCode(t, err, "board.migration_maintenance")
		// Zero moves: both legacy files remain intact in root operations/.
		testassert.Eq(t, testkit.ReadFile(t, oldPrep), string(prepBytes))
		testassert.Eq(t, testkit.ReadFile(t, oldComm), string(commBytes))
		if exists, _ := fs.RegularFileExists(root, control(root, "operations", "pending", "legacy-a.json")); exists {
			t.Fatal("legacy-a must not exist in pending/ after refused partition")
		}
		// With maintenance=true, kernel allows and partitionJournal moves both records.
		testassert.True(t, testassert.OkOf(journalpartition.Step(legState, journalpartition.PartitionWindowAllowed{Maintenance: true, ActiveCards: true}, journalpartition.Params{})), "kernel must allow legacy partition with maintenance=true")
		testassert.NoErr(t, partitionJournal(root, records, InitOptions{Maintenance: true}), "maintenance partition")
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
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(MoveEntry(e, root, "working")))
		unpartRec := OperationRecord{Schema: 1, ID: "unpart-only", Phase: "committed"}
		testassert.NoErr(t, writeJSON(root, control(root, "operations", "pending", "unpart-only.json"), unpartRec, false))
		records, err := operationRecords(root)
		testassert.NoErr(t, err)
		// Kernel allows PendingCommitted even with Maintenance=false and ActiveCards=true.
		st, _ := journalSlotState("pending", "committed", false)
		testassert.True(t, testassert.OkOf(journalpartition.Step(st, journalpartition.PartitionWindowAllowed{Maintenance: false, ActiveCards: true}, journalpartition.Params{})), "kernel must allow pendingCommitted partition without maintenance window")
		testassert.NoErr(t, partitionJournal(root, records, InitOptions{Maintenance: false}), "unpartitioned-only partition")
		if exists, _ := fs.RegularFileExists(root, control(root, "operations", "committed", "unpart-only.json")); !exists {
			t.Fatal("unpart-only was not moved to committed/")
		}
	})
}

func TestJournalRetentionAndMigrationPinningRefinesKernel(t *testing.T) {
	root := tempBoard(t)
	testassert.NoErr(t, ensureControl(root))
	const total = committedJournalRetention + 5
	for i := range total {
		name := fmt.Sprintf("hist-%04d", i)
		path := control(root, "operations", "committed", name+".json")
		testassert.NoErr(t, writeJSON(root, path, OperationRecord{Schema: 1, ID: name, Phase: "committed"}, false))
		stamp := time.Unix(2000+int64(i), 0)
		testassert.NoErr(t, os.Chtimes(path, stamp, stamp))
	}
	// Pin the oldest record via control/migrations/hist-0000/.
	pinnedID := "hist-0000"
	testassert.NoErr(t, os.MkdirAll(control(root, "migrations", pinnedID), 0o700))

	var pruned int
	err := withJournalLock(root, false, func() error {
		return pruneCommitted(root, func(stage string) error {
			if stage == "journal-pruned" {
				pruned++
			}
			return nil
		})
	})
	testassert.NoErr(t, err, "pruneCommitted")
	testassert.Eq(t, pruned, 4, "pruned %d files, want 4 (5 past retention minus 1 pinned)", pruned)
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
		testassert.NoErr(t, err)
		testassert.NotEq(t, exists, kernelPrunes, "record %s (rank=%d pinned=%v): exists=%v, kernelPrunes=%v", name, rank, pinned, exists, kernelPrunes)
	}
	// Negative control 1: corrupt control/migrations/ (regular file) fails closed with zero deletions.
	testassert.NoErr(t, os.WriteFile(control(root, "migrations", "corrupt-file"), []byte("bad"), 0o600))
	// Add an extra old unpinned file to ensure zero deletions occur when staging is invalid.
	extra := control(root, "operations", "committed", "hist-0001.json")
	testassert.NoErr(t, writeJSON(root, extra, OperationRecord{Schema: 1, ID: "hist-0001", Phase: "committed"}, false))
	stamp := time.Unix(1500, 0)
	testassert.NoErr(t, os.Chtimes(extra, stamp, stamp))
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
	testassert.False(t, testassert.OkOf(journalpartition.Step(pinnedState, journalpartition.Prune{StagingValid: true, WithinRetention: false}, journalpartition.Params{})), "pinned state must refuse Prune")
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
		testassert.NoErr(t, err, "bypassed Prune StagingValid guard returned unexpected")
		if exists, _ := fs.RegularFileExists(root, extra); exists {
			t.Fatal("bypassed Prune StagingValid guard did not delete extra record; shell was not driven by kernel")
		}
	})
}

// A takeover of 1.0.0 left the start attempt pending under a card that names the
// new executor. Adoption refuses with a localized error that names the takeover,
// and the attempt stays pending. A card outside working and review gets the same.
func TestOldTakenOverPendingRefusesAdoption(t *testing.T) {
	root := tempBoard(t)
	s := legacyStartedCard(t, root, "legacy-taken-over")
	id := s.Entry.TaskID
	legacyAttempt(t, root, s, "stuck-attempt", "pending", 0)
	testassert.NoErr(t, writeLegacyTakeover(root, transactionSnapshot(t, root, id), "claude", "claude 1.0.0-takeover", "tmux:$1:@1:%1"))
	s = transactionSnapshot(t, root, id)
	testassert.NoErr(t, testassert.ErrOf(BindExecutionCursor(root, s.Entry)))
	_, err := AdoptExecution(root, s, "user")
	var e *Error
	testassert.False(t, !errors.As(err, &e) || e.Code != "board.adopt_start_identity_changed" || !strings.Contains(e.Message, "--agent") || !strings.Contains(e.Message, "--decision"), "err=%v", err)
	if r := cursorRecord(t, root, id); r.Status != ExecutionPending {
		t.Fatalf("record %+v", r)
	}
	matching := cursorRecord(t, root, id)
	matching.Owner, matching.Session = MetadataFrom(s.Text, FieldOwner), MetadataFrom(s.Text, FieldSession)
	testassert.NoErr(t, CheckAdoptable(s, matching), "a matching identity in working")
	done := s
	done.Entry.State = "done"
	if err = CheckAdoptable(done, matching); !errors.As(err, &e) || e.Code != "board.adopt_start_identity_changed" {
		t.Fatalf("err=%v", err)
	}
}

// A member reclaimed without a handoff never reconciles by itself. Its reason keeps
// the fixed phrase and names the exit after the user's decision, in every language.
func TestMissingHandoffBlockNamesTheRecoverExit(t *testing.T) {
	for lang, ask := range map[string]string{"en": "ask the user", "cn": "先请示用户", "ja": "まずユーザーに報告して判断を仰ぎ"} {
		t.Run(lang, func(t *testing.T) {
			root := tempBoard(t)
			langtest.PreserveSelection(t, config.CLILanguage, config.ApplyLanguageArgument)
			config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
			ids, c := blockedGroup(t, root)
			reason := c.Members[ids[0]].Blocked.Reason
			for _, want := range []string{"execution cycle changed without lifecycle handoff", "kander coordinator recover", ask} {
				testassert.Contains(t, reason, want, "reason=%q, want %q", reason, want)
			}
			testassert.False(t, strings.Index(reason, "kander coordinator recover") < strings.Index(reason, ask), "reason=%q names recover before asking the user", reason)
		})
	}
}

// The pre-check of a liveness slot finds a prepared record of its group, ignores
// one of another group, and never lists the committed partition, which can
// hold many records: even a name there that a full journal read refuses does
// not reach it.
func TestRequireNoPendingForReadsOnlyUncommittedRecords(t *testing.T) {
	const group, other = "00000000-pending-for-group", "00000000-other-group"
	root := tempBoard(t)
	stop := errors.New("injected interruption")
	err := withTransactionCheckpoint(t.Context(), root, LockScope{Groups: []string{group}}, func(stage string) error {
		if stage == "prepared" {
			return stop
		}
		return nil
	}, func(tx *Transaction) error { return tx.PutGroup(group, "slot.json", "{}\n") })
	testassert.ErrIs(t, err, stop, "checkpoint did not interrupt")
	var rejection *Error
	if err := RequireNoPendingFor(root, group); !errors.As(err, &rejection) || rejection.Code != "board.transaction_pending" {
		t.Fatalf("a prepared record of the group: %v", err)
	}
	testassert.NoErr(t, RequireNoPendingFor(root, other), "a prepared record of another group")

	committed := control(root, "operations", "committed")
	testassert.NoErr(t, os.MkdirAll(committed, 0o700))
	testassert.NoErr(t, os.WriteFile(committed+"/not-a-record", []byte("x"), 0o600))
	testassert.Err(t, testassert.ErrOf(journalFiles(root)), "the full journal listing must refuse the name, or this test proves nothing")
	testassert.NoErr(t, RequireNoPendingFor(root, other), "the committed partition must not be listed")
	if err := RequireNoPendingFor(root, group); !errors.As(err, &rejection) || rejection.Code != "board.transaction_pending" {
		t.Fatalf("the prepared record must still be found: %v", err)
	}
}

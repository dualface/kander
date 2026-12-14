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
	"github.com/dualface/kander/v2/internal/i18n/langtest"
	"github.com/dualface/kander/v2/internal/statemachine/journaldecode"
	"github.com/dualface/kander/v2/internal/statemachine/journalpartition"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func TestJournalDecodeRefinesKernel(t *testing.T) {
	t.Run("entry_classify", func(t *testing.T) {
		root := tempBoard(t)
		testassert.NoErr(t, ensureControl(root))
		// Valid record in root + atomic temp remnant + partition dirs ("pending", "committed").
		testassert.NoErr(t, writeJSON(root, control(root, "operations", "op1.json"), OperationRecord{Schema: 1, ID: "op1", Phase: "committed"}, false))
		testkit.WriteFile(t, control(root, "operations", ".op1.json.123.456.tmp"), "tmp")
		testassert.NoErr(t, writeJSON(root, control(root, "operations", "pending", "op2.json"), OperationRecord{Schema: 1, ID: "op2", Phase: "prepared"}, false))
		files, err := journalFilesIn(root, "", "pending", "committed")
		testassert.NoErr(t, err, "valid journal layout refused")
		testassert.Len(t, files, 2)
		// Confirm kernel agrees on root partition dir, temp file, and regular valid files.
		testassert.Eq(t, journalDecodeAction(journaldecode.EntryClassify{InRoot: true, IsPartitionDir: true}), journaldecode.EntryActionSkipPartitionDir, "root partition dir")
		testassert.Eq(t, journalDecodeAction(journaldecode.EntryClassify{InRoot: false, IsPartitionDir: true}), journaldecode.EntryActionRejectInvalid, "non-root partition dir")
		testassert.Eq(t, journalDecodeAction(journaldecode.EntryClassify{IsRegularFile: true, IsTempFile: true}), journaldecode.EntryActionSkipTemp, "temp file")

		// Subdirectory named "pending" inside pending/ must be rejected (inRoot = false).
		subDir := control(root, "operations", "pending", "pending")
		testassert.NoErr(t, os.Mkdir(subDir, 0o700))
		requireBoardCode(t, testassert.ErrOf(journalFilesIn(root, "pending")), "board.transaction_invalid")
		testassert.NoErr(t, os.Remove(subDir))

		// Case-insensitive duplicate across partitions must be rejected.
		testassert.NoErr(t, writeJSON(root, control(root, "operations", "committed", "OP1.json"), OperationRecord{Schema: 1, ID: "OP1", Phase: "committed"}, false))
		testassert.Eq(t, journalDecodeAction(journaldecode.EntryClassify{IsRegularFile: true, NameValid: true, Duplicate: true}), journaldecode.EntryActionRejectInvalid, "duplicate entry kernel")
		requireBoardCode(t, testassert.ErrOf(journalFilesIn(root, "", "pending", "committed")), "board.transaction_invalid")
	})

	t.Run("decode_record", func(t *testing.T) {
		for _, tc := range []struct {
			name, data string
			file       journalFile
			wantAllow  bool
			ev         journaldecode.DecodeRecord
		}{
			{"valid_pending_prepared", `{"schema":1,"operation_id":"op1","phase":"prepared"}`, journalFile{name: "op1.json", partition: "pending"}, true, journaldecode.DecodeRecord{SchemaOk: true, NameMatches: true, Phase: journaldecode.RecordPhasePrepared, Partition: journaldecode.PartitionKindPending}},
			{"valid_committed_committed", `{"schema":1,"operation_id":"op1","phase":"committed"}`, journalFile{name: "op1.json", partition: "committed"}, true, journaldecode.DecodeRecord{SchemaOk: true, NameMatches: true, Phase: journaldecode.RecordPhaseCommitted, Partition: journaldecode.PartitionKindCommitted}},
			{"reject_committed_partition_with_prepared_phase", `{"schema":1,"operation_id":"op1","phase":"prepared"}`, journalFile{name: "op1.json", partition: "committed"}, false, journaldecode.DecodeRecord{SchemaOk: true, NameMatches: true, Phase: journaldecode.RecordPhasePrepared, Partition: journaldecode.PartitionKindCommitted}},
			{"reject_bad_schema", `{"schema":2,"operation_id":"op1","phase":"committed"}`, journalFile{name: "op1.json", partition: "committed"}, false, journaldecode.DecodeRecord{SchemaOk: false, NameMatches: true, Phase: journaldecode.RecordPhaseCommitted, Partition: journaldecode.PartitionKindCommitted}},
			{"reject_name_mismatch", `{"schema":1,"operation_id":"other","phase":"committed"}`, journalFile{name: "op1.json", partition: "pending"}, false, journaldecode.DecodeRecord{SchemaOk: true, NameMatches: false, Phase: journaldecode.RecordPhaseCommitted, Partition: journaldecode.PartitionKindPending}},
			{"reject_unknown_phase", `{"schema":1,"operation_id":"op1","phase":"staged"}`, journalFile{name: "op1.json", partition: "pending"}, false, journaldecode.DecodeRecord{SchemaOk: true, NameMatches: true, Phase: journaldecode.RecordPhaseOther, Partition: journaldecode.PartitionKindPending}},
		} {
			t.Run(tc.name, func(t *testing.T) {
				testassert.Eq(t, journalDecodeAction(tc.ev) == journaldecode.EntryActionAllow, tc.wantAllow, "kernel verdict")
				_, err := decodeJournalRecord([]byte(tc.data), tc.file)
				if tc.wantAllow {
					testassert.NoErr(t, err)
				} else {
					requireBoardCode(t, err, "board.transaction_invalid")
				}
			})
		}
	})
}

func TestJournalPartitionCommitAndPendingRefinement(t *testing.T) {
	root := tempBoard(t)
	s := transactionCard(t, root, "jp-two-step", false)
	opID, before := "op-two-step-01", s.Text
	rec := OperationRecord{
		Schema: 1, ID: opID, Phase: "prepared",
		Revisions: map[string]uint64{s.Entry.TaskID: s.Revision + 1},
		Files:     []FileChange{{Path: filepath.Join(s.Entry.State, s.Entry.TaskID, "spec.md"), Before: &before, After: s.Text + "\nUpdated body.\n"}},
	}
	pendingPath := control(root, "operations", "pending", opID+".json")
	testassert.NoErr(t, writeOperation(root, pendingPath, rec, false))

	// Step 1: Prepared in pending/ -> Prepared bucket, RequirePublishedOperation refuses.
	st0, ok := journalSlotState("pending", "prepared", false)
	testassert.False(t, !ok || journalpartition.ClassifyPending(st0, journalpartition.Params{}) != journalpartition.PendingKindPrepared, "prepared projection mismatch: %+v %v", st0, ok)
	testassert.False(t, journalpartition.PublishedVisible(st0, journalpartition.Params{}), "prepared record must not be publishedVisible")
	ops, err := PendingOperationIDs(root)
	testassert.False(t, err != nil || !slices.Equal(ops.Prepared, []string{opID}) || len(ops.Unpartitioned) != 0, "prepared PendingOperationIDs=%+v err=%v", ops, err)
	requireBoardCode(t, RequirePublishedOperation(root, opID), "board.transaction_pending")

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
	testassert.NoErr(t, writeJSON(root, control(root, "operations", "legacy-prep.json"), OperationRecord{Schema: 1, ID: "legacy-prep", Phase: "prepared"}, false))
	testassert.NoErr(t, writeJSON(root, control(root, "operations", "legacy-comm.json"), OperationRecord{Schema: 1, ID: "legacy-comm", Phase: "committed"}, false))
	ops, err = PendingOperationIDs(root)
	testassert.False(t, err != nil || !slices.Equal(ops.Prepared, []string{"legacy-prep"}) || !slices.Equal(ops.Unpartitioned, []string{opID}), "mixed PendingOperationIDs=%+v err=%v", ops, err)
	legCommState, _ := journalSlotState("", "committed", false)
	testassert.Eq(t, journalpartition.ClassifyPending(legCommState, journalpartition.Params{}), journalpartition.PendingKindNone, "legacyCommitted must classify as PendingKindNone")

	// Step 4: Partitioning finishes rename to committed/, matching kernel PartitionMove.
	testassert.NoErr(t, partitionJournal(root, mustOpRecords(t, root), InitOptions{Maintenance: true}), "partitionJournal")
	st2, ok := journalpartition.Step(st1, journalpartition.PartitionMove{}, journalpartition.Params{})
	testassert.False(t, !ok || st2.Slot != journalpartition.SlotCommitted, "kernel PartitionMove mismatch: %+v %v", st2, ok)
	testassert.True(t, mustRegularExists(t, root, control(root, "operations", "committed", opID+".json")), "expected %s in committed/", opID)
	testassert.NoErr(t, RequirePublishedOperation(root, opID), "absent pending file after partition must pass RequirePublishedOperation")

	// Step 5: Fail-closed checks on RequirePublishedOperation (bad ID and corrupt pending JSON).
	requireBoardCode(t, RequirePublishedOperation(root, "../escape"), "board.transaction_invalid")
	corruptID := "corrupt-op"
	testkit.WriteFile(t, control(root, "operations", "pending", corruptID+".json"), "{not json")
	testassert.Err(t, RequirePublishedOperation(root, corruptID), "corrupt pending journal file must fail closed")
}

func TestJournalPartitionMaintenanceWindowAndZeroMoves(t *testing.T) {
	makeActive := func(t *testing.T, root, slug string) {
		t.Helper()
		card := transactionCard(t, root, slug, false)
		updateSnapshot(t, root, card, readyText(card))
		e := mustMoveEntry(t, root, transactionSnapshot(t, root, card.Entry.TaskID).Entry, "todo")
		mustMoveEntry(t, root, e, "working")
	}
	t.Run("legacy_blocked_with_active_cards_performs_zero_moves", func(t *testing.T) {
		root := tempBoard(t)
		makeActive(t, root, "active-card")
		oldPrep, oldComm := control(root, "operations", "legacy-a.json"), control(root, "operations", "legacy-b.json")
		prepText := "{\"schema\":1,\"operation_id\":\"legacy-a\",\"phase\":\"prepared\"}\n"
		commText := "{\"schema\":1,\"operation_id\":\"legacy-b\",\"phase\":\"committed\"}\n"
		testkit.WriteFile(t, oldPrep, prepText)
		testkit.WriteFile(t, oldComm, commText)
		records := mustOpRecords(t, root)

		// Kernel refuses legacy partition when maintenance=false and activeCards=true.
		legState, _ := journalSlotState("", "prepared", false)
		testassert.False(t, testassert.OkOf(journalpartition.Step(legState, journalpartition.PartitionWindowAllowed{Maintenance: false, ActiveCards: true}, journalpartition.Params{})), "kernel must refuse legacy partition without maintenance window")

		requireBoardCode(t, partitionJournal(root, records, InitOptions{Maintenance: false}), "board.migration_maintenance")
		// Zero moves: both legacy files remain intact in root operations/.
		testassert.Eq(t, testkit.ReadFile(t, oldPrep), prepText)
		testassert.Eq(t, testkit.ReadFile(t, oldComm), commText)
		testassert.False(t, mustRegularExists(t, root, control(root, "operations", "pending", "legacy-a.json")), "legacy-a must not exist in pending/ after refused partition")
		// With maintenance=true, kernel allows and partitionJournal moves both records.
		testassert.True(t, testassert.OkOf(journalpartition.Step(legState, journalpartition.PartitionWindowAllowed{Maintenance: true, ActiveCards: true}, journalpartition.Params{})), "kernel must allow legacy partition with maintenance=true")
		testassert.NoErr(t, partitionJournal(root, records, InitOptions{Maintenance: true}), "maintenance partition")
		testassert.True(t, mustRegularExists(t, root, control(root, "operations", "pending", "legacy-a.json")), "legacy-a not moved to pending/")
		testassert.True(t, mustRegularExists(t, root, control(root, "operations", "committed", "legacy-b.json")), "legacy-b not moved to committed/")
	})

	t.Run("unpartitioned_only_partitions_without_maintenance_or_scan", func(t *testing.T) {
		root := tempBoard(t)
		makeActive(t, root, "active-unpart")
		testassert.NoErr(t, writeJSON(root, control(root, "operations", "pending", "unpart-only.json"), OperationRecord{Schema: 1, ID: "unpart-only", Phase: "committed"}, false))
		records := mustOpRecords(t, root)
		// Kernel allows PendingCommitted even with Maintenance=false and ActiveCards=true.
		st, _ := journalSlotState("pending", "committed", false)
		testassert.True(t, testassert.OkOf(journalpartition.Step(st, journalpartition.PartitionWindowAllowed{Maintenance: false, ActiveCards: true}, journalpartition.Params{})), "kernel must allow pendingCommitted partition without maintenance window")
		testassert.NoErr(t, partitionJournal(root, records, InitOptions{Maintenance: false}), "unpartitioned-only partition")
		testassert.True(t, mustRegularExists(t, root, control(root, "operations", "committed", "unpart-only.json")), "unpart-only was not moved to committed/")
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
	testassert.NoErr(t, withJournalLock(root, false, func() error {
		return pruneCommitted(root, func(stage string) error {
			if stage == "journal-pruned" {
				pruned++
			}
			return nil
		})
	}), "pruneCommitted")
	testassert.Eq(t, pruned, 4, "pruned %d files, want 4 (5 past retention minus 1 pinned)", pruned)
	// Compare every record's disk outcome against journalpartition.Prune.
	for i := range total {
		name := fmt.Sprintf("hist-%04d", i)
		// Descending order index: newest (total-1) is rank 0, oldest (0) is rank total-1.
		rank, pinned := (total-1)-i, name == pinnedID
		st := journalpartition.State{Slot: journalpartition.SlotCommitted, StagedMigration: pinned, Published: true}
		_, kernelPrunes := journalpartition.Step(st, journalpartition.Prune{StagingValid: true, WithinRetention: rank < committedJournalRetention}, journalpartition.Params{})
		exists := mustRegularExists(t, root, control(root, "operations", "committed", name+".json"))
		testassert.NotEq(t, exists, kernelPrunes, "record %s (rank=%d pinned=%v): exists=%v, kernelPrunes=%v", name, rank, pinned, exists, kernelPrunes)
	}
	// Negative control 1: corrupt control/migrations/ (regular file) fails closed with zero deletions.
	testkit.WriteFile(t, control(root, "migrations", "corrupt-file"), "bad")
	// Add an extra old unpinned file to ensure zero deletions occur when staging is invalid.
	extra := control(root, "operations", "committed", "hist-0001.json")
	testassert.NoErr(t, writeJSON(root, extra, OperationRecord{Schema: 1, ID: "hist-0001", Phase: "committed"}, false))
	stamp := time.Unix(1500, 0)
	testassert.NoErr(t, os.Chtimes(extra, stamp, stamp))
	requireBoardCode(t, withJournalLock(root, false, func() error {
		return pruneCommitted(root, func(string) error { return nil })
	}), "board.transaction_invalid")
	testassert.True(t, mustRegularExists(t, root, extra), "invalid migration staging deleted a committed journal record")

	// Negative control 2: dropping StagedMigration pin allows pruning whereas pinned state refuses.
	pinnedState := journalpartition.State{Slot: journalpartition.SlotCommitted, StagedMigration: true, Published: true}
	unpinnedState := journalpartition.State{Slot: journalpartition.SlotCommitted, StagedMigration: false, Published: true}
	testassert.False(t, testassert.OkOf(journalpartition.Step(pinnedState, journalpartition.Prune{StagingValid: true, WithinRetention: false}, journalpartition.Params{})), "pinned state must refuse Prune")
	next, ok := journalpartition.Step(unpinnedState, journalpartition.Prune{StagingValid: true, WithinRetention: false}, journalpartition.Params{})
	testassert.False(t, !ok || next.Slot != journalpartition.SlotPruned, "unpinned state should accept Prune -> SlotPruned, got %+v %v", next, ok)

	// Negative control 3 (production-path bypass detection): overriding journalPartitionStep to
	// bypass NameValid / StagingValid refusals causes production RequirePublishedOperation and
	// pruneCommitted to accept the invalid ID and delete the committed record respectively,
	// proving both rejection branches are actively controlled by the kernel verdict.
	t.Run("production_bypass_detection", func(t *testing.T) {
		origStep := journalPartitionStep
		t.Cleanup(func() { journalPartitionStep = origStep })

		// 3a. Bad operation ID with real kernel refuses before disk access; bypassed kernel accepts.
		requireBoardCode(t, RequirePublishedOperation(root, "bad id"), "board.transaction_invalid")
		journalPartitionStep = func(s journalpartition.State, ev journalpartition.Event, p journalpartition.Params) (journalpartition.State, bool) {
			if _, isReq := ev.(journalpartition.RequirePublished); isReq {
				return s, true
			}
			return origStep(s, ev, p)
		}
		testassert.NoErr(t, RequirePublishedOperation(root, "bad id"), "bypassed RequirePublished guard must be observable")

		// 3b. Invalid staging entry with bypassed Prune guard erroneously deletes hist-0001.json.
		journalPartitionStep = func(s journalpartition.State, ev journalpartition.Event, p journalpartition.Params) (journalpartition.State, bool) {
			if pr, isPrune := ev.(journalpartition.Prune); isPrune && !pr.StagingValid {
				pr.StagingValid = true
				return origStep(s, pr, p)
			}
			return origStep(s, ev, p)
		}
		testassert.NoErr(t, withJournalLock(root, false, func() error {
			return pruneCommitted(root, func(string) error { return nil })
		}), "bypassed Prune StagingValid guard returned unexpected")
		testassert.False(t, mustRegularExists(t, root, extra), "bypassed Prune StagingValid guard did not delete extra record; shell was not driven by kernel")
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
	e := requireBoardCode(t, testassert.ErrOf(AdoptExecution(root, s, "user")), "board.adopt_start_identity_changed")
	testassert.Contains(t, e.Message, "--agent")
	testassert.Contains(t, e.Message, "--decision")
	testassert.Eq(t, cursorRecord(t, root, id).Status, ExecutionPending)
	matching := cursorRecord(t, root, id)
	matching.Owner, matching.Session = MetadataFrom(s.Text, FieldOwner), MetadataFrom(s.Text, FieldSession)
	testassert.NoErr(t, CheckAdoptable(s, matching), "a matching identity in working")
	done := s
	done.Entry.State = "done"
	requireBoardCode(t, CheckAdoptable(done, matching), "board.adopt_start_identity_changed")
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
	requireBoardCode(t, RequireNoPendingFor(root, group), "board.transaction_pending", "a prepared record of the group")
	testassert.NoErr(t, RequireNoPendingFor(root, other), "a prepared record of another group")

	committed := control(root, "operations", "committed")
	testassert.NoErr(t, os.MkdirAll(committed, 0o700))
	testkit.WriteFile(t, committed+"/not-a-record", "x")
	testassert.Err(t, testassert.ErrOf(journalFiles(root)), "the full journal listing must refuse the name, or this test proves nothing")
	testassert.NoErr(t, RequireNoPendingFor(root, other), "the committed partition must not be listed")
	requireBoardCode(t, RequireNoPendingFor(root, group), "board.transaction_pending", "the prepared record must still be found")
}

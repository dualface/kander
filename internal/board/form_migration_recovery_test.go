package board

import (
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/formmigration"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func formMigrationFixture(t *testing.T, root, id, before, after string) (*OperationRecord, FormMigration) {
	t.Helper()
	testassert.NoErr(t, ensureControl(root))
	legacyMigrationCard(t, root, "todo", id, false, before)
	m := FormMigration{
		From:   filepath.Join("todo", id+".md"),
		To:     filepath.Join("todo", id),
		Before: before,
		After:  after,
	}
	rec := &OperationRecord{
		Schema:     1,
		ID:         "mig-op-01",
		Phase:      "prepared",
		Purpose:    "migration",
		Revisions:  map[string]uint64{id: 1},
		Migrations: []FormMigration{m},
	}
	return rec, m
}

// assertOriginalBytesSafe checks the concrete Lean invariant OriginalBytesSafe:
// at least one of source, stage/spec.md, stage/original, or target/spec.md holds
// the complete m.Before or m.After bytes.
func assertOriginalBytesSafe(t *testing.T, root string, rec *OperationRecord, m FormMigration) {
	t.Helper()
	_, origName := migrationWriteNames(rec.ID, m)
	stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
	candidates := []string{
		filepath.Join(root, m.From),
		filepath.Join(stage, "spec.md"),
		filepath.Join(stage, origName),
		filepath.Join(root, m.To, "spec.md"),
	}
	for _, p := range candidates {
		data, exists, err := fs.ReadRegularFileIfExists(root, p)
		testassert.NoErr(t, err, "reading %s", p)
		if exists && (string(data) == m.Before || string(data) == m.After) {
			return
		}
	}
	t.Fatalf("OriginalBytesSafe violated: none of %v holds before or after bytes", candidates)
}

func TestFormMigrationAllCheckpointsAndPartialPrefixRecovery(t *testing.T) {
	const before = "# Legacy Card\n\n- TYPE: Chore\n\nBody text with [link](notes.txt).\n"
	const after = "# Legacy Card\n\n- TYPE: Chore\n- SIZE: small\n\nBody text with [link](../notes.txt).\n"
	checkpoints := []string{
		"migration-stage",
		"migration-source",
		"migration-write-created",
		"migration-write-synced",
		"migration-original-saved",
		"migration-write-published",
		"migration-original-removed",
		"migration-size",
		"migration-publish",
	}
	stopErr := errors.New("simulated crash at migration checkpoint")

	for _, cp := range checkpoints {
		t.Run("crash_at_"+cp, func(t *testing.T) {
			root := tempBoard(t)
			rec, m := formMigrationFixture(t, root, "20261210-mig-cp-task", before, after)

			hit := false
			err := applyMigration(root, rec, m, func(stage string) error {
				if stage == cp {
					hit = true
					return stopErr
				}
				return nil
			})
			testassert.False(t, !hit || !errors.Is(err, stopErr), "checkpoint %s: hit=%v err=%v", cp, hit, err)
			assertOriginalBytesSafe(t, root, rec, m)
			// Resume to completion with no further faults.
			testassert.NoErr(t, applyMigration(root, rec, m, func(string) error { return nil }), "resume after %s", cp)
			got, err := os.ReadFile(filepath.Join(root, m.To, "spec.md"))
			if err != nil || string(got) != after {
				t.Fatalf("final spec.md after %s: got=%q err=%v", cp, string(got), err)
			}
			if _, err := os.Lstat(filepath.Join(root, m.From)); !os.IsNotExist(err) {
				t.Fatalf("source file still exists after %s: %v", cp, err)
			}
			stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
			if _, err := os.Lstat(stage); !os.IsNotExist(err) {
				t.Fatalf("stage dir still exists after %s: %v", cp, err)
			}
			// Idempotent re-run selects MigrationActionDone.
			testassert.Eq(t, formMigrationAction(formmigration.ApplyDecision{
				Source: formmigration.SrcStateAbsent,
				Target: formmigration.TgtStateAfter,
				Stage:  formmigration.StageStateAbsent,
			}), formmigration.MigrationActionDone, "expected MigrationActionDone")
			testassert.NoErr(t, applyMigration(root, rec, m, func(string) error { return nil }), "idempotent re-run after %s", cp)
		})
	}

	t.Run("partial_prefix_append_before_original_save", func(t *testing.T) {
		root := tempBoard(t)
		rec, m := formMigrationFixture(t, root, "20261210-mig-prefix1-task", before, after)
		err := applyMigration(root, rec, m, func(stage string) error {
			if stage == "migration-write-created" {
				return stopErr
			}
			return nil
		})
		testassert.ErrIs(t, err, stopErr, "expected stopErr")
		rewriteName, _ := migrationWriteNames(rec.ID, m)
		stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
		prefix := after[:len(after)/2]
		testassert.NoErr(t, os.WriteFile(filepath.Join(stage, rewriteName), []byte(prefix), 0o600))
		testassert.Eq(t, formMigrationAction(formmigration.RewriteDecision{
			Spec:     formmigration.SpecStateBefore,
			Rewrite:  formmigration.RewriteStatePrefix,
			Original: formmigration.OrigStateAbsent,
		}), formmigration.MigrationActionAppendAndSave, "kernel RewriteDecision for prefix")
		testassert.NoErr(t, applyMigration(root, rec, m, func(string) error { return nil }), "resume partial prefix")
		got, err := os.ReadFile(filepath.Join(root, m.To, "spec.md"))
		if err != nil || string(got) != after {
			t.Fatalf("final spec after partial prefix: got=%q want=%q err=%v", string(got), after, err)
		}
	})

	t.Run("partial_prefix_append_after_original_save", func(t *testing.T) {
		root := tempBoard(t)
		rec, m := formMigrationFixture(t, root, "20261210-mig-prefix2-task", before, after)
		err := applyMigration(root, rec, m, func(stage string) error {
			if stage == "migration-original-saved" {
				return stopErr
			}
			return nil
		})
		testassert.ErrIs(t, err, stopErr, "expected stopErr")
		// Simulate partial rewrite file while original holds before and spec.md is absent.
		rewriteName, _ := migrationWriteNames(rec.ID, m)
		stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
		testassert.NoErr(t, os.WriteFile(filepath.Join(stage, rewriteName), []byte(after[:12]), 0o600))
		testassert.Eq(t, formMigrationAction(formmigration.RewriteDecision{
			Spec:     formmigration.SpecStateAbsent,
			Rewrite:  formmigration.RewriteStatePrefix,
			Original: formmigration.OrigStateBefore,
		}), formmigration.MigrationActionAppendAndPublish, "kernel RewriteDecision for post-save prefix")
		testassert.NoErr(t, applyMigration(root, rec, m, func(string) error { return nil }), "resume post-save partial prefix")
		got, err := os.ReadFile(filepath.Join(root, m.To, "spec.md"))
		if err != nil || string(got) != after {
			t.Fatalf("final spec after post-save prefix: got=%q want=%q err=%v", string(got), after, err)
		}
	})
}

func TestFormMigrationAfterEqualsBeforeFastPathAndNegativeControl(t *testing.T) {
	root := tempBoard(t)
	testassert.NoErr(t, ensureControl(root))
	const doc = "# Already Sized\n\n- TYPE: Chore\n- SIZE: small\n"
	stage := control(root, "migrations", "mig-eq", "20261210-eq-task")
	testassert.NoErr(t, os.MkdirAll(stage, 0o700))
	testassert.NoErr(t, os.WriteFile(filepath.Join(stage, "spec.md"), []byte(doc), 0o600))
	m := FormMigration{Before: doc, After: doc}
	err := rewriteMigrationDocument(root, stage, "mig-eq", m, func(cp string) error {
		t.Fatalf("unexpected write checkpoint %q on After==Before fast path", cp)
		return nil
	})
	testassert.NoErr(t, err, "After==Before fast path")
	testassert.Eq(t, // Negative control: checking Before before After yields SpecStateBefore -> AppendAndSave instead of Done.
		formMigrationAction(formmigration.RewriteDecision{
			Spec:     formmigration.SpecStateAfter,
			Rewrite:  formmigration.RewriteStateAbsent,
			Original: formmigration.OrigStateAbsent,
		}), formmigration.MigrationActionDone, "SpecStateAfter must select Done")
	if got := formMigrationAction(formmigration.RewriteDecision{
		Spec:     formmigration.SpecStateBefore,
		Rewrite:  formmigration.RewriteStateAbsent,
		Original: formmigration.OrigStateAbsent,
	}); got != formmigration.MigrationActionAppendAndSave {
		t.Fatalf("negative control: reversed projection SpecStateBefore selects %v, want AppendAndSave", got)
	}
}

func TestFormMigrationIOShortCircuitAndCheckpointOrder(t *testing.T) {
	const before = "# Card\n- TYPE: Chore\n"
	const after = "# Card\n- TYPE: Chore\n- SIZE: small\n"

	t.Run("target_plus_source_short_circuits_without_reading_target_spec", func(t *testing.T) {
		root := tempBoard(t)
		rec, m := formMigrationFixture(t, root, "20261210-short-task", before, after)
		// Create empty target directory WITHOUT spec.md. If applyMigration read to/spec.md
		// before checking sourceExists||stageExists, it would fail with os.ErrNotExist instead
		// of board.transaction_conflict.
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, m.To), 0o700))
		err := applyMigration(root, rec, m, func(string) error { return nil })
		requireBoardErrorCode(t, err, "board.transaction_conflict")
	})

	t.Run("checkpoint_migration_stage_fires_before_stageHasFile_conflict", func(t *testing.T) {
		root := tempBoard(t)
		rec, m := formMigrationFixture(t, root, "20261210-order-task", before, after)
		stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
		testassert.NoErr(t, os.MkdirAll(stage, 0o700))
		stagedSpec := filepath.Join(stage, "spec.md")
		testassert.NoErr(t, os.WriteFile(stagedSpec, []byte(before), 0o600))
		var seen []string
		err := applyMigration(root, rec, m, func(cp string) error {
			seen = append(seen, cp)
			return nil
		})
		requireBoardErrorCode(t, err, "board.transaction_conflict")
		testassert.False(t, len(seen) != 1 || seen[0] != "migration-stage", "checkpoints seen = %v, want [migration-stage]", seen)
		// Zero-mutation check: both source and stage/spec.md stay intact.
		testassert.Eq(t, testkit.ReadFile(t, filepath.Join(root, m.From)), before)
		testassert.Eq(t, testkit.ReadFile(t, stagedSpec), before)
	})
}

func TestFormMigrationTamperStagingWindowStructureRefinement(t *testing.T) {
	const before = "# Card\n- TYPE: Chore\n"
	const after = "# Card\n- TYPE: Chore\n- SIZE: small\n"

	t.Run("tampered_source_and_rewrite_zero_mutation", func(t *testing.T) {
		root := tempBoard(t)
		rec, m := formMigrationFixture(t, root, "20261210-tamper-task", before, after)
		tampered := before + "tampered"
		testassert.NoErr(t, os.WriteFile(filepath.Join(root, m.From), []byte(tampered), 0o600))
		err := applyMigration(root, rec, m, func(string) error { return nil })
		requireBoardErrorCode(t, err, "board.transaction_conflict")
		if got, _ := os.ReadFile(filepath.Join(root, m.From)); string(got) != tampered {
			t.Fatal("tampered source was modified")
		}

		// Non-prefix rewrite bytes in stage must fail closed with zero mutation.
		stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
		testassert.NoErr(t, os.MkdirAll(stage, 0o700))
		testassert.NoErr(t, os.WriteFile(filepath.Join(stage, "spec.md"), []byte(before), 0o600))
		rewriteName, _ := migrationWriteNames(rec.ID, m)
		badRewrite := filepath.Join(stage, rewriteName)
		testassert.NoErr(t, os.WriteFile(badRewrite, []byte("not-a-prefix"), 0o600))
		err = rewriteMigrationDocument(root, stage, rec.ID, m, func(string) error { return nil })
		requireBoardErrorCode(t, err, "board.transaction_conflict")
		if got, _ := os.ReadFile(badRewrite); string(got) != "not-a-prefix" {
			t.Fatal("corrupt rewrite file was modified")
		}
	})

	t.Run("validate_migration_staging_parent_and_child", func(t *testing.T) {
		root := tempBoard(t)
		testassert.NoErr(t, ensureControl(root))
		// Unknown operation ID under control/migrations/ -> board.transaction_invalid.
		orphan := control(root, "migrations", "unknown-op")
		testassert.NoErr(t, os.MkdirAll(orphan, 0o700))
		requireBoardErrorCode(t, validateMigrationStaging(root, nil), "board.transaction_invalid")
		testassert.NoErr(t, os.Remove(orphan))

		// Committed migration record with leftover child directory -> board.transaction_conflict.
		rec := OperationRecord{
			Schema:     1,
			ID:         "committed-mig",
			Phase:      "committed",
			Purpose:    "migration",
			Migrations: []FormMigration{{From: "todo/20261210-a-task.md", To: "todo/20261210-a-task"}},
		}
		leftover := control(root, "migrations", rec.ID, "20261210-a-task")
		testassert.NoErr(t, os.MkdirAll(leftover, 0o700))
		requireBoardErrorCode(t, validateMigrationStaging(root, []OperationRecord{rec}), "board.transaction_conflict")
	})

	t.Run("structure_decision_harmless_vs_blocked", func(t *testing.T) {
		root := tempBoard(t)
		note := filepath.Join(root, "todo", "README.txt")
		testassert.NoErr(t, os.WriteFile(note, []byte("notes"), 0o600))
		b := Board{Problems: []Problem{{Path: note, Message: "unexpected file"}}}
		// No migration changes + harmless non-card file -> WarnIgnore (nil).
		testassert.NoErr(t, migrationStructure(root, b, false), "harmless non-card file with changes=false refused")
		// With migration changes -> RejectStructure.
		requireBoardErrorCode(t, migrationStructure(root, b, true), "board.migration_structure")

		// A -task.md file is never harmless even with changes=false.
		badTask := filepath.Join(root, "todo", "broken-task.md")
		testassert.NoErr(t, os.WriteFile(badTask, []byte("bad"), 0o600))
		bTask := Board{Problems: []Problem{{Path: badTask, Message: "invalid task"}}}
		requireBoardErrorCode(t, migrationStructure(root, bTask, false), "board.migration_structure")
	})
}

func TestFormMigrationOutOfBoundsPathReplayZeroMutation(t *testing.T) {
	const body = "# Escaped\n- TYPE: Chore\n"
	cases := []struct {
		name string
		from string
		to   string
	}{
		{
			name: "from_traversal_outside_root",
			from: "../outside-20261210-oob-task.md",
			to:   "todo/20261210-oob-task",
		},
		{
			name: "to_traversal_outside_root",
			from: "todo/20261210-oob-task.md",
			to:   "../../escape-20261210-oob-task",
		},
		{
			name: "from_to_mismatch_invalid_pair",
			from: "todo/20261210-other-task.md",
			to:   "todo/20261210-oob-task",
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			parent := t.TempDir()
			root := filepath.Join(parent, "board")
			testassert.NoErr(t, InitStorage(root))
			// Place a real card and an outside file to assert zero filesystem writes on refusal.
			cardPath := legacyMigrationCard(t, root, "todo", "20261210-oob-task", false, body)
			outsidePath := filepath.Join(parent, "outside-20261210-oob-task.md")
			testassert.NoErr(t, os.WriteFile(outsidePath, []byte(body), 0o600))
			opID := "op-oob-mig"
			rec := OperationRecord{
				Schema:    1,
				ID:        opID,
				Phase:     "prepared",
				Purpose:   "migration",
				Revisions: map[string]uint64{"20261210-oob-task": 1},
				Migrations: []FormMigration{{
					From:   tc.from,
					To:     tc.to,
					Before: body,
					After:  body,
				}},
			}
			opPath := control(root, "operations", "pending", opID+".json")
			testassert.NoErr(t, os.MkdirAll(filepath.Dir(opPath), 0o700))
			testassert.NoErr(t, writeJSON(root, opPath, rec, false))

			// Valid JSON journal carrying out-of-bounds migration paths must fail closed with zero mutation.
			err := RecoverTransactions(root)
			requireBoardErrorCode(t, err, "board.transaction_invalid")

			if _, statErr := os.Lstat(control(root, "migrations", opID)); !os.IsNotExist(statErr) {
				t.Fatalf("staging dir created on out-of-bounds migration refusal: %v", statErr)
			}
			if _, statErr := os.Lstat(filepath.Join(root, "todo", "20261210-oob-task")); !os.IsNotExist(statErr) {
				t.Fatalf("target dir created on out-of-bounds migration refusal: %v", statErr)
			}
			testassert.Eq(t, testkit.ReadFile(t, cardPath), body)
			testassert.Eq(t, testkit.ReadFile(t, outsidePath), body)
			if exists, _ := fs.RegularFileExists(root, opPath); !exists {
				t.Fatal("pending invalid migration record was removed instead of preserved as evidence")
			}
		})
	}
}

func TestCreationAndInitialReceiptRecoverAsOneOperation(t *testing.T) {
	const group = "00000000-create-receipt-group"
	for _, point := range []string{"after", "prepared", "files", "revision", "committed"} {
		t.Run(point, func(t *testing.T) {
			root := tempBoard(t)
			id := todayPrefix() + "-create-recovery-task"
			stop := errors.New("injected creation interruption")
			var initial Snapshot
			extension := TransactionExtension{Groups: []string{group}, After: func(tx *Transaction) error {
				var ok bool
				initial, ok = tx.OperationResult().(Snapshot)
				testassert.False(t, !ok || initial.Entry.TaskID != id || initial.Revision != 1 || initial.OperationID == "", "initial snapshot missing: %+v", initial)
				data, err := json.Marshal(initial)
				if err != nil {
					return err
				}
				if point == "after" {
					return stop
				}
				return tx.PutGroup(group, "receipt.json", string(data))
			}}
			err := withTransactionCheckpoint(t.Context(), root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(stage string) error {
				if stage == point {
					return stop
				}
				return nil
			}, func(tx *Transaction) error {
				_, err := newTask(tx, root, NewTaskInput{Kind: "chore", Slug: "create-recovery", Title: "  Original title  ", Language: "en", Large: true})
				return err
			}, extension)
			testassert.ErrIs(t, err, stop, "checkpoint did not interrupt")
			if point == "prepared" {
				// A retry before recovery must not publish a replacement receipt.
				_, err := NewTaskWithTransaction(root, NewTaskInput{Kind: "chore", Slug: "create-recovery", Title: "Other title", Language: "en"}, TransactionExtension{Groups: []string{group}})
				var rejection *Error
				testassert.False(t, !errors.As(err, &rejection) || rejection.Code != "board.transaction_pending", "pending creation accepted another producer: %v", err)
			}
			testassert.NoErr(t, RecoverTransactions(root))
			if point == "after" {
				view, err := LoadBoard(root)
				testassert.False(t, err != nil || len(view.Entries) != 0, "failed preparation published a card: %v", err)
				return
			}
			got := transactionSnapshot(t, root, id)
			// Version is a local file handle identity, absent before publication
			// and excluded from serialized snapshots and service receipts.
			got.Entry.Version = nil
			testassert.DeepEq(t, got, initial, "creation recovery changed initial result: got=%+v initial=%+v", got, initial)
			err = WithTransaction(root, LockScope{Groups: []string{group}, ReadOnly: true}, func(tx *Transaction) error {
				raw, found, err := tx.ReadGroup(group, "receipt.json")
				if err != nil {
					return err
				}
				var saved Snapshot
				testassert.False(t, !found || json.Unmarshal(raw, &saved) != nil || !reflect.DeepEqual(saved, initial), "creation receipt did not recover with its card")
				return nil
			})
			testassert.NoErr(t, err)
			testassert.Eq(t, got.Entry.Document, filepath.Join(got.Entry.Path, "spec.md"), "creation did not retain directory-card identity")
		})
	}
}

// The started members were archived by the service at 43850583. The fixtures
// preserve their archive image, exclusion, revisions, entry moves and plan
// pointer writes. The older backlog fixture contains only the archive record.
func TestRecoverLegacyGroupWithdrawal(t *testing.T) {
	for _, tc := range []struct {
		name            string
		history         string
		legacyOriginal  bool
		corruptOriginal bool
		dropRevision    uint64
		clearCreation   bool
		badReceipt      bool
		change          func(*OperationRecord, *ReviewExclusion)
		recover         bool
	}{
		{name: "unplanned original", recover: true},
		{name: "planned original", history: "planned", recover: true},
		{name: "legacy matching live original", history: "planned", legacyOriginal: true, recover: true},
		{name: "legacy conflicting live original", history: "planned", legacyOriginal: true, corruptOriginal: true},
		{name: "planned missing identity", history: "planned", change: func(_ *OperationRecord, e *ReviewExclusion) { e.PlanID = "" }},
		{name: "planned wrong identity", history: "planned", change: func(_ *OperationRecord, e *ReviewExclusion) { e.PlanID = "other-plan" }},
		{name: "absent earlier revision", dropRevision: 2},
		{name: "revision one lacks creation", clearCreation: true},
		{name: "archive alone", history: "backlog"},
		{name: "damaged compact receipt", badReceipt: true},
		{name: "invented plan", change: func(_ *OperationRecord, e *ReviewExclusion) { e.PlanID = "unrelated-plan" }},
		{name: "wrong group", change: func(_ *OperationRecord, e *ReviewExclusion) { e.TaskGroup = "20261209-other-group" }},
		{name: "wrong decision", change: func(_ *OperationRecord, e *ReviewExclusion) { e.Decision = "elsewhere" }},
		{name: "wrong cycle", change: func(_ *OperationRecord, e *ReviewExclusion) { e.Cycle = "other" }},
		{name: "wrong result", change: func(_ *OperationRecord, e *ReviewExclusion) { e.Result = "completed" }},
		{name: "another operation", change: func(_ *OperationRecord, e *ReviewExclusion) { e.ExclusionID = "different" }},
		{name: "missing original", change: func(r *OperationRecord, _ *ReviewExclusion) { r.Files = nil }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			fixture := struct {
				Archive OperationRecord
				History []OperationRecord
			}{}
			name := "reopened-unplanned-history.json"
			if tc.history == "planned" {
				name = "reopened-planned-history.json"
			}
			if tc.history == "backlog" {
				name = "reopened-group-archive.json"
			}
			data, err := os.ReadFile(filepath.Join("testdata", name))
			testassert.NoErr(t, err)
			if tc.history == "backlog" {
				err = json.Unmarshal(data, &fixture.Archive)
			} else {
				err = json.Unmarshal(data, &fixture)
			}
			testassert.NoErr(t, err)
			normalize := func(r *OperationRecord) {
				for i := range r.Entries {
					entry := &r.Entries[i]
					entry.From, entry.To = filepath.FromSlash(entry.From), filepath.FromSlash(entry.To)
				}
				for i := range r.Files {
					r.Files[i].Path = filepath.FromSlash(r.Files[i].Path)
				}
			}
			r := fixture.Archive
			normalize(&r)
			orig, f := &r.Entries[0], &r.Files[0]
			var e ReviewExclusion
			testassert.NoErr(t, json.Unmarshal([]byte(f.After), &e))
			id := e.TaskID
			writeControl(t, filepath.Join(root, orig.To, "spec.md"), orig.Text)
			testassert.NoErr(t, ensureControl(root))
			testassert.NoErr(t, writeJSON(root, control(root, "versions", id+".json"), versionRecord{Revision: r.Revisions[id], OperationID: r.ID, ContractFrozen: true}, true))
			for i := range fixture.History {
				prior := &fixture.History[i]
				if prior.Revisions[id] == tc.dropRevision {
					continue
				}
				if tc.clearCreation && prior.Revisions[id] == 1 {
					prior.Entries = nil
				}
				normalize(prior)
				testassert.NoErr(t, writeJSON(root, control(root, "operations", "committed", prior.ID+".json"), prior, true))
			}
			receiptPath := control(root, "groups", pruneControlGroup, pruneReceiptName(id))
			if tc.legacyOriginal {
				receipt := pruneReceipt{Schema: 1, TaskID: id, Plans: []string{"old-plan"}}
				writeControl(t, receiptPath, reviewJSON(receipt))
				live := e
				if tc.corruptOriginal {
					live.PlanID = ""
				}
				writeControl(t, filepath.Join(root, f.Path), reviewJSON(live))
			}
			if tc.badReceipt {
				writeControl(t, receiptPath, "{bad")
			}
			if tc.change != nil {
				tc.change(&r, &e)
			}
			b, err := json.Marshal(e)
			testassert.NoErr(t, err)
			f.After = string(b)
			if err = writeJSON(root, control(root, "operations", "committed", r.ID+".json"), r, true); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				testassert.NoErr(t, RecoverTransactions(root))
				p, err := IntegrationReviewProgress(root, id)
				if tc.recover {
					testassert.False(t, err != nil || p.Status != "excluded" || p.Exclusion == nil || (reviewJSON(p.Exclusion) != reviewJSON(e) || p.Exclusion.Decision != "withdraw-old"), "original not recovered: %+v %v", p, err)
				} else if err == nil || p.Status == "excluded" || !strings.Contains(err.Error(), id) {
					t.Fatalf("invalid withdrawal accepted or unnamed: %+v, %v", p, err)
				}
				if tc.badReceipt {
					raw, err := os.ReadFile(receiptPath)
					testassert.False(t, err != nil || string(raw) != "{bad", "damaged receipt changed: %q %v", raw, err)
				} else if !tc.recover && tc.legacyOriginal {
					saved, err := readPruneReceipt(root, id)
					if err != nil || saved.Withdrawal != nil || !slices.Equal(saved.Plans, []string{"old-plan"}) {
						t.Fatal("legacy conflicting receipt changed", err)
					}
				} else if !tc.recover {
					if _, err := os.Stat(receiptPath); !os.IsNotExist(err) {
						t.Fatalf("wrote an unverified withdrawal: %v", err)
					}
				}
				if tc.recover && tc.history == "planned" {
					saved, err := readPruneReceipt(root, id)
					testassert.False(t, err != nil || !slices.Equal(saved.Plans, []string{"old-plan"}), "lost independently recovered plan: %v %v", saved.Plans, err)
				}
			}
		})
	}
}

func TestGroupWithdrawalAfterPlanPruning(t *testing.T) {
	root := tempBoard(t)
	id := pruneCard(t, root, "closed-plan-member", "20261209-reopened-group")
	plan := gatePlan(t, root, []string{id}, archiveRequirements())
	report := archiveWithReport(t, root, id)
	testassert.False(t, report.Err != nil || len(report.Plans) != 1 || report.Plans[0] != plan.PlanID, "prune did not remove the plan: %+v", report)
	receipt, err := readPruneReceipt(root, id)
	testassert.False(t, err != nil || receipt.Withdrawal == nil || receipt.Withdrawal.PlanID != plan.PlanID, "prune receipt: %+v %v", receipt, err)
	original := *receipt.Withdrawal
	for _, left := range []string{"pointer and marker", "marker only"} {
		pointer := reviewPath(root, "task-plans", id+".json")
		marker := reviewPath(root, "tracked-cycles", id+".json")
		if left == "pointer and marker" {
			writeControl(t, pointer, reviewJSON(map[string]string{"plan_id": plan.PlanID}))
		} else if err := os.Remove(pointer); err != nil {
			t.Fatal(err)
		}
		writeControl(t, marker, reviewJSON(map[string]string{"cycle": original.Cycle}))
		progress, err := IntegrationReviewProgress(root, id)
		testassert.False(t, err != nil || progress.Status != "excluded", "%s blocked original withdrawal: %s, %v", left, progress.Status, err)
		testassert.NoErr(t, os.Remove(marker))
	}
	for _, tc := range []struct{ dir, name, text string }{
		{"task-plans", id, reviewJSON(map[string]string{"plan_id": "unrelated-plan"})},
		{"tracked-cycles", id, reviewJSON(map[string]string{"cycle": "stale-cycle"})},
		{"plans", plan.PlanID, reviewJSON(plan)},
	} {
		path := reviewPath(root, tc.dir, tc.name+".json")
		writeControl(t, path, tc.text)
		if p, err := IntegrationReviewProgress(root, id); err == nil || p.Status == "excluded" {
			t.Fatalf("accepted conflicting %s: %+v %v", tc.dir, p, err)
		}
		testassert.NoErr(t, os.Remove(path))
	}
	for _, change := range []func(*ReviewExclusion){
		func(e *ReviewExclusion) { e.PlanID = "" },
		func(e *ReviewExclusion) { e.ExclusionID = "another-operation" },
	} {
		edited := original
		change(&edited)
		receipt.Withdrawal = &edited
		testassert.NoErr(t, writeJSON(root, control(root, "groups", pruneControlGroup, pruneReceiptName(id)), receipt, true))
		if p, err := IntegrationReviewProgress(root, id); err == nil || p.Status == "excluded" {
			t.Fatalf("accepted changed original %+v", edited)
		}
	}
	receipt.Withdrawal = &original
	testassert.NoErr(t, writeJSON(root, control(root, "groups", pruneControlGroup, pruneReceiptName(id)), receipt, true))

	for _, cut := range []string{"complete", "original still present"} {
		if cut == "original still present" {
			testassert.NoErr(t, writeJSON(root, reviewPath(root, "exclusions", id+".json"), original, true))
		}
		p, err := IntegrationReviewProgress(root, id)
		testassert.False(t, err != nil || p.Status != "excluded" || p.Exclusion.PlanID != plan.PlanID, "%s: %+v %v", cut, p, err)
	}
	conflict := original
	conflict.Reason = "different decision basis"
	testassert.NoErr(t, writeJSON(root, reviewPath(root, "exclusions", id+".json"), conflict, true))
	if p, err := IntegrationReviewProgress(root, id); err == nil || p.Status == "excluded" {
		t.Fatalf("accepted conflicting copies at the cleanup cut: %+v, %v", p, err)
	}
	testassert.NoErr(t, writeJSON(root, reviewPath(root, "exclusions", id+".json"), original, true))
	testassert.NoErr(t, testassert.ErrOf(PruneArchived(root)))
	receipt.Withdrawal.Decision = "unrelated"
	if err = writeJSON(root, control(root, "groups", pruneControlGroup, pruneReceiptName(id)), receipt, true); err != nil {
		t.Fatal(err)
	}
	if p, err := IntegrationReviewProgress(root, id); err == nil || p.Status == "excluded" {
		t.Fatalf("accepted an unrelated cancellation: %+v %v", p, err)
	}
}

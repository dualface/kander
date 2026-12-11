package board

import (
	"errors"
	"os"
	"path/filepath"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/formmigration"
)

func formMigrationFixture(t *testing.T, root, id, before, after string) (*OperationRecord, FormMigration) {
	t.Helper()
	if err := ensureControl(root); err != nil {
		t.Fatal(err)
	}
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
		if err != nil {
			t.Fatalf("reading %s: %v", p, err)
		}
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
			if !hit || !errors.Is(err, stopErr) {
				t.Fatalf("checkpoint %s: hit=%v err=%v", cp, hit, err)
			}
			assertOriginalBytesSafe(t, root, rec, m)

			// Resume to completion with no further faults.
			if err := applyMigration(root, rec, m, func(string) error { return nil }); err != nil {
				t.Fatalf("resume after %s failed: %v", cp, err)
			}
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
			if got := formMigrationAction(formmigration.ApplyDecision{
				Source: formmigration.SrcStateAbsent,
				Target: formmigration.TgtStateAfter,
				Stage:  formmigration.StageStateAbsent,
			}); got != formmigration.MigrationActionDone {
				t.Fatalf("expected MigrationActionDone, got %v", got)
			}
			if err := applyMigration(root, rec, m, func(string) error { return nil }); err != nil {
				t.Fatalf("idempotent re-run after %s failed: %v", cp, err)
			}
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
		if !errors.Is(err, stopErr) {
			t.Fatalf("expected stopErr, got %v", err)
		}
		rewriteName, _ := migrationWriteNames(rec.ID, m)
		stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
		prefix := after[:len(after)/2]
		if err := os.WriteFile(filepath.Join(stage, rewriteName), []byte(prefix), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := formMigrationAction(formmigration.RewriteDecision{
			Spec:     formmigration.SpecStateBefore,
			Rewrite:  formmigration.RewriteStatePrefix,
			Original: formmigration.OrigStateAbsent,
		}); got != formmigration.MigrationActionAppendAndSave {
			t.Fatalf("kernel RewriteDecision for prefix: got %v, want AppendAndSave", got)
		}
		if err := applyMigration(root, rec, m, func(string) error { return nil }); err != nil {
			t.Fatalf("resume partial prefix failed: %v", err)
		}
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
		if !errors.Is(err, stopErr) {
			t.Fatalf("expected stopErr, got %v", err)
		}
		// Simulate partial rewrite file while original holds before and spec.md is absent.
		rewriteName, _ := migrationWriteNames(rec.ID, m)
		stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
		if err := os.WriteFile(filepath.Join(stage, rewriteName), []byte(after[:12]), 0o600); err != nil {
			t.Fatal(err)
		}
		if got := formMigrationAction(formmigration.RewriteDecision{
			Spec:     formmigration.SpecStateAbsent,
			Rewrite:  formmigration.RewriteStatePrefix,
			Original: formmigration.OrigStateBefore,
		}); got != formmigration.MigrationActionAppendAndPublish {
			t.Fatalf("kernel RewriteDecision for post-save prefix: got %v, want AppendAndPublish", got)
		}
		if err := applyMigration(root, rec, m, func(string) error { return nil }); err != nil {
			t.Fatalf("resume post-save partial prefix failed: %v", err)
		}
		got, err := os.ReadFile(filepath.Join(root, m.To, "spec.md"))
		if err != nil || string(got) != after {
			t.Fatalf("final spec after post-save prefix: got=%q want=%q err=%v", string(got), after, err)
		}
	})
}

func TestFormMigrationAfterEqualsBeforeFastPathAndNegativeControl(t *testing.T) {
	root := tempBoard(t)
	if err := ensureControl(root); err != nil {
		t.Fatal(err)
	}
	const doc = "# Already Sized\n\n- TYPE: Chore\n- SIZE: small\n"
	stage := control(root, "migrations", "mig-eq", "20261210-eq-task")
	if err := os.MkdirAll(stage, 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(stage, "spec.md"), []byte(doc), 0o600); err != nil {
		t.Fatal(err)
	}
	m := FormMigration{Before: doc, After: doc}
	err := rewriteMigrationDocument(root, stage, "mig-eq", m, func(cp string) error {
		t.Fatalf("unexpected write checkpoint %q on After==Before fast path", cp)
		return nil
	})
	if err != nil {
		t.Fatalf("After==Before fast path failed: %v", err)
	}
	// Negative control: checking Before before After yields SpecStateBefore -> AppendAndSave instead of Done.
	if got := formMigrationAction(formmigration.RewriteDecision{
		Spec:     formmigration.SpecStateAfter,
		Rewrite:  formmigration.RewriteStateAbsent,
		Original: formmigration.OrigStateAbsent,
	}); got != formmigration.MigrationActionDone {
		t.Fatalf("SpecStateAfter must select Done, got %v", got)
	}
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
		if err := os.MkdirAll(filepath.Join(root, m.To), 0o700); err != nil {
			t.Fatal(err)
		}
		err := applyMigration(root, rec, m, func(string) error { return nil })
		requireBoardErrorCode(t, err, "board.transaction_conflict")
	})

	t.Run("checkpoint_migration_stage_fires_before_stageHasFile_conflict", func(t *testing.T) {
		root := tempBoard(t)
		rec, m := formMigrationFixture(t, root, "20261210-order-task", before, after)
		stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
		if err := os.MkdirAll(stage, 0o700); err != nil {
			t.Fatal(err)
		}
		stagedSpec := filepath.Join(stage, "spec.md")
		if err := os.WriteFile(stagedSpec, []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
		var seen []string
		err := applyMigration(root, rec, m, func(cp string) error {
			seen = append(seen, cp)
			return nil
		})
		requireBoardErrorCode(t, err, "board.transaction_conflict")
		if len(seen) != 1 || seen[0] != "migration-stage" {
			t.Fatalf("checkpoints seen = %v, want [migration-stage]", seen)
		}
		// Zero-mutation check: both source and stage/spec.md stay intact.
		if got, err := os.ReadFile(filepath.Join(root, m.From)); err != nil || string(got) != before {
			t.Fatalf("source altered on conflict: err=%v", err)
		}
		if got, err := os.ReadFile(stagedSpec); err != nil || string(got) != before {
			t.Fatalf("stage/spec.md altered on conflict: err=%v", err)
		}
	})
}

func TestFormMigrationTamperStagingWindowStructureRefinement(t *testing.T) {
	const before = "# Card\n- TYPE: Chore\n"
	const after = "# Card\n- TYPE: Chore\n- SIZE: small\n"

	t.Run("tampered_source_and_rewrite_zero_mutation", func(t *testing.T) {
		root := tempBoard(t)
		rec, m := formMigrationFixture(t, root, "20261210-tamper-task", before, after)
		tampered := before + "tampered"
		if err := os.WriteFile(filepath.Join(root, m.From), []byte(tampered), 0o600); err != nil {
			t.Fatal(err)
		}
		err := applyMigration(root, rec, m, func(string) error { return nil })
		requireBoardErrorCode(t, err, "board.transaction_conflict")
		if got, _ := os.ReadFile(filepath.Join(root, m.From)); string(got) != tampered {
			t.Fatal("tampered source was modified")
		}

		// Non-prefix rewrite bytes in stage must fail closed with zero mutation.
		stage := control(root, "migrations", rec.ID, filepath.Base(m.To))
		if err := os.MkdirAll(stage, 0o700); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(filepath.Join(stage, "spec.md"), []byte(before), 0o600); err != nil {
			t.Fatal(err)
		}
		rewriteName, _ := migrationWriteNames(rec.ID, m)
		badRewrite := filepath.Join(stage, rewriteName)
		if err := os.WriteFile(badRewrite, []byte("not-a-prefix"), 0o600); err != nil {
			t.Fatal(err)
		}
		err = rewriteMigrationDocument(root, stage, rec.ID, m, func(string) error { return nil })
		requireBoardErrorCode(t, err, "board.transaction_conflict")
		if got, _ := os.ReadFile(badRewrite); string(got) != "not-a-prefix" {
			t.Fatal("corrupt rewrite file was modified")
		}
	})

	t.Run("validate_migration_staging_parent_and_child", func(t *testing.T) {
		root := tempBoard(t)
		if err := ensureControl(root); err != nil {
			t.Fatal(err)
		}
		// Unknown operation ID under control/migrations/ -> board.transaction_invalid.
		orphan := control(root, "migrations", "unknown-op")
		if err := os.MkdirAll(orphan, 0o700); err != nil {
			t.Fatal(err)
		}
		requireBoardErrorCode(t, validateMigrationStaging(root, nil), "board.transaction_invalid")
		if err := os.Remove(orphan); err != nil {
			t.Fatal(err)
		}

		// Committed migration record with leftover child directory -> board.transaction_conflict.
		rec := OperationRecord{
			Schema:     1,
			ID:         "committed-mig",
			Phase:      "committed",
			Purpose:    "migration",
			Migrations: []FormMigration{{From: "todo/20261210-a-task.md", To: "todo/20261210-a-task"}},
		}
		leftover := control(root, "migrations", rec.ID, "20261210-a-task")
		if err := os.MkdirAll(leftover, 0o700); err != nil {
			t.Fatal(err)
		}
		requireBoardErrorCode(t, validateMigrationStaging(root, []OperationRecord{rec}), "board.transaction_conflict")
	})

	t.Run("structure_decision_harmless_vs_blocked", func(t *testing.T) {
		root := tempBoard(t)
		note := filepath.Join(root, "todo", "README.txt")
		if err := os.WriteFile(note, []byte("notes"), 0o600); err != nil {
			t.Fatal(err)
		}
		b := Board{Problems: []Problem{{Path: note, Message: "unexpected file"}}}
		// No migration changes + harmless non-card file -> WarnIgnore (nil).
		if err := migrationStructure(root, b, false); err != nil {
			t.Fatalf("harmless non-card file with changes=false refused: %v", err)
		}
		// With migration changes -> RejectStructure.
		requireBoardErrorCode(t, migrationStructure(root, b, true), "board.migration_structure")

		// A -task.md file is never harmless even with changes=false.
		badTask := filepath.Join(root, "todo", "broken-task.md")
		if err := os.WriteFile(badTask, []byte("bad"), 0o600); err != nil {
			t.Fatal(err)
		}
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
			if err := InitStorage(root); err != nil {
				t.Fatal(err)
			}
			// Place a real card and an outside file to assert zero filesystem writes on refusal.
			cardPath := legacyMigrationCard(t, root, "todo", "20261210-oob-task", false, body)
			outsidePath := filepath.Join(parent, "outside-20261210-oob-task.md")
			if err := os.WriteFile(outsidePath, []byte(body), 0o600); err != nil {
				t.Fatal(err)
			}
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
			if err := os.MkdirAll(filepath.Dir(opPath), 0o700); err != nil {
				t.Fatal(err)
			}
			if err := writeJSON(root, opPath, rec, false); err != nil {
				t.Fatal(err)
			}

			// Valid JSON journal carrying out-of-bounds migration paths must fail closed with zero mutation.
			err := RecoverTransactions(root)
			requireBoardErrorCode(t, err, "board.transaction_invalid")

			if _, statErr := os.Lstat(control(root, "migrations", opID)); !os.IsNotExist(statErr) {
				t.Fatalf("staging dir created on out-of-bounds migration refusal: %v", statErr)
			}
			if _, statErr := os.Lstat(filepath.Join(root, "todo", "20261210-oob-task")); !os.IsNotExist(statErr) {
				t.Fatalf("target dir created on out-of-bounds migration refusal: %v", statErr)
			}
			if got, readErr := os.ReadFile(cardPath); readErr != nil || string(got) != body {
				t.Fatalf("existing card altered on refusal: err=%v", readErr)
			}
			if got, readErr := os.ReadFile(outsidePath); readErr != nil || string(got) != body {
				t.Fatalf("outside file altered on refusal: err=%v", readErr)
			}
			if exists, _ := fs.RegularFileExists(root, opPath); !exists {
				t.Fatal("pending invalid migration record was removed instead of preserved as evidence")
			}
		})
	}
}

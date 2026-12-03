package board

import (
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/fs"
)

type scanGateFixture struct {
	ids        []string
	closed     ReviewRun
	exempt     string
	exemptPlan ReviewPlan
}

func newScanGateFixture(t *testing.T, root string) scanGateFixture {
	t.Helper()
	var exempt []string
	for _, suffix := range []string{"a", "b", "c"} {
		id := standaloneScanGateCard(t, root, "scan-exempt-"+suffix)
		exemptReviewFixture(t, root, id)
		exempt = append(exempt, id)
	}
	closed := standaloneScanGateCard(t, root, "scan-closed")
	other := standaloneScanGateCard(t, root, "scan-other")
	open := standaloneScanGateCard(t, root, "scan-open")
	group := []string{gateCard(t, root, "scan-group-a"), gateCard(t, root, "scan-group-b")}
	run := scanFixtureReviewed(t, root, "closed", []string{closed})
	scanFixtureReviewed(t, root, "other", []string{other})
	scanFixtureReviewed(t, root, "group", group)
	scanFixturePlan(t, root, "open", []string{open})
	scanFixtureFill(t, root, 5, run)
	var p ReviewPlan
	if err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) (err error) {
		p, _, err = readTaskPlan(tx, exempt[0])
		return err
	}); err != nil {
		t.Fatal(err)
	}
	return scanGateFixture{ids: append(append(exempt, closed, other, open), group...), closed: run, exempt: exempt[0], exemptPlan: p}
}

func standaloneScanGateCard(t *testing.T, root, slug string) string {
	t.Helper()
	s := transactionCard(t, root, slug, false)
	text, err := setMetadata(readyText(s), FieldOwner, "codex")
	if err != nil {
		t.Fatal(err)
	}
	text, err = setMetadata(text, FieldTaskBranch, "evidence")
	if err != nil {
		t.Fatal(err)
	}
	id := s.Entry.TaskID
	if err = WithTransaction(root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		if err := tx.Put(id, "spec.md", text); err != nil {
			return err
		}
		return tx.Relocate(id, "working")
	}); err != nil {
		t.Fatal(err)
	}
	return id
}

func copyScanGateFixture(t *testing.T, base string) string {
	t.Helper()
	root := t.TempDir()
	if err := os.CopyFS(root, os.DirFS(base)); err != nil {
		t.Fatal(err)
	}
	return root
}

func scanGateVariants() []string {
	return []string{"clean", "stray-file", "bad-name-dir", "missing-run-json", "malformed-json", "unknown-field",
		"identity-mismatch", "unplanned-run", "closed-run-changed", "foreign-member", "foreign-member-published",
		"plan-pointer-broken", "plan-invalid-member", "pending-record", "runs-symlink-member"}
}

func (f scanGateFixture) damage(t *testing.T, root, variant string) {
	t.Helper()
	const filler = "fill-0000"
	name := reviewRunName(f.closed.RunID)
	switch variant {
	case "clean":
	case "stray-file":
		scanFixtureWrite(t, root, "runs/stray", "stray")
	case "bad-name-dir":
		scanFixtureWrite(t, root, "runs/INVALID/placeholder", "placeholder")
	case "missing-run-json":
		if err := os.Remove(control(root, "groups", reviewControlGroup, reviewRunName(filler))); err != nil {
			t.Fatal(err)
		}
	case "malformed-json":
		scanFixtureWrite(t, root, reviewRunName(filler), "{")
	case "unknown-field":
		scanFixtureWrite(t, root, reviewRunName(filler), `{"unknown":true}`)
	case "identity-mismatch":
		scanFixtureWrite(t, root, reviewRunName(filler), reviewJSON(f.closed))
	case "unplanned-run":
		run := f.closed
		run.RunID, run.BatchID, run.TaskIDs = filler, "unplanned", []string{f.exempt}
		scanFixtureWrite(t, root, reviewRunName(filler), reviewJSON(run))
	case "closed-run-changed":
		f.closed.DurationMS++
		scanFixtureWrite(t, root, name, reviewJSON(f.closed))
	case "foreign-member", "foreign-member-published":
		f.closed.TaskIDs = append(f.closed.TaskIDs, f.exempt)
		if variant == "foreign-member-published" {
			f.closed.Published = maps.Clone(f.closed.Published)
			f.closed.Published[f.exempt] = true
		}
		scanFixtureWrite(t, root, name, reviewJSON(f.closed))
	case "plan-pointer-broken":
		scanFixtureWrite(t, root, taskPlanName(f.exempt), "{")
	case "plan-invalid-member":
		f.exemptPlan.TaskIDs = append(f.exemptPlan.TaskIDs, "../invalid")
		scanFixtureWrite(t, root, planName(f.exemptPlan.PlanID), reviewJSON(f.exemptPlan))
	case "pending-record":
		s := transactionSnapshot(t, root, f.exempt)
		before := s.Text
		op := OperationRecord{Schema: 1, ID: "check-pending", Phase: "prepared", Revisions: map[string]uint64{f.exempt: s.Revision + 1},
			Files: []FileChange{{Path: filepath.Join("working", f.exempt, "spec.md"), Before: &before, After: before + "\n"}}}
		if err := writeOperation(root, control(root, "operations", "pending", op.ID+".json"), op, false); err != nil {
			t.Fatal(err)
		}
	case "runs-symlink-member":
		if err := os.Symlink(control(root, "groups", reviewControlGroup, "runs", filler), control(root, "groups", reviewControlGroup, "runs", "linked")); err != nil {
			t.Skipf("creating symlinks: %v", err)
		}
	default:
		t.Fatalf("unknown variant %q", variant)
	}
}

func TestReviewScanLegacyEquivalence(t *testing.T) {
	base := tempBoard(t)
	f := newScanGateFixture(t, base)
	for _, variant := range append(scanGateVariants(), "no-runs", "empty-runs", "abandoned-run") {
		t.Run(variant, func(t *testing.T) {
			root := copyScanGateFixture(t, base)
			switch variant {
			case "no-runs", "empty-runs":
				path := control(root, "groups", reviewControlGroup, "runs")
				if err := os.RemoveAll(path); err != nil {
					t.Fatal(err)
				}
				if variant == "empty-runs" {
					if err := os.Mkdir(path, 0o700); err != nil {
						t.Fatal(err)
					}
				}
			case "abandoned-run":
				run := f.closed
				run.RunID, run.BatchID, run.TaskIDs = "fill-0000", "unplanned", []string{f.exempt}
				run.Abandonment = &ReviewAbandonment{}
				scanFixtureWrite(t, root, reviewRunName(run.RunID), reviewJSON(run))
			default:
				f.damage(t, root, variant)
			}
			if err := WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
				for range 2 {
					for _, id := range []string{f.closed.BatchID, "absent", "unplanned"} {
						b := ReviewBatch{BatchID: id}
						want, oldErr := legacyBatchRuns(tx, b)
						got, err := batchRuns(tx, b)
						if !reflect.DeepEqual(got, want) || scanError(err) != scanError(oldErr) {
							t.Errorf("batch %s: got %v, %v; want %v, %v", id, got, err, want, oldErr)
						}
					}
					for _, enforce := range []bool{false, true} {
						for _, skip := range []bool{false, true} {
							want, oldListed, oldErr := legacyUnplannedReviewRun(tx, f.exemptPlan, f.exemptPlan.TaskIDs, enforce, skip)
							got, listed, err := unplannedReviewRun(tx, f.exemptPlan, f.exemptPlan.TaskIDs, enforce, skip)
							if got != want || listed != oldListed || scanError(err) != scanError(oldErr) {
								t.Errorf("enforce=%v, skip=%v: got %q,%v,%v; want %q,%v,%v", enforce, skip, got, listed, err, want, oldListed, oldErr)
							}
						}
					}
				}
				return nil
			}); err != nil {
				t.Fatal(err)
			}
		})
	}
}

func TestReviewGateBatchLegacyEquivalence(t *testing.T) {
	base := tempBoard(t)
	f := newScanGateFixture(t, base)
	for _, variant := range scanGateVariants() {
		t.Run(variant, func(t *testing.T) {
			root := copyScanGateFixture(t, base)
			f.damage(t, root, variant)
			for _, importHistory := range []bool{false, true} {
				current, legacy := CheckReviewGate, legacyCheckReviewGate
				if importHistory {
					current, legacy = checkImportReviewGate, legacyCheckImportReviewGate
				}
				got, want := current(root, f.ids), legacy(root, f.ids)
				if !reflect.DeepEqual(got, want) {
					t.Errorf("gate import=%v: got %+v; want %+v", importHistory, got, want)
				}
				gotCode, gotOut, gotLines, gotErr := checkBoard(root, nil, true, importHistory)
				wantCode, wantOut, wantLines, wantErr := legacyCheckBoard(root, nil, true, importHistory)
				slices.Sort(gotLines)
				slices.Sort(wantLines)
				if gotCode != wantCode || gotOut != wantOut || !slices.Equal(gotLines, wantLines) || scanError(gotErr) != scanError(wantErr) {
					t.Errorf("board import=%v: got %d, %q, %q, %v; want %d, %q, %q, %v", importHistory, gotCode, gotOut, gotLines, gotErr, wantCode, wantOut, wantLines, wantErr)
				}
				if variant == "clean" && (gotCode != 0 || len(got) != 0 || len(gotLines) != 0 || gotErr != nil) {
					t.Errorf("clean fixture must pass: %d, %v, %v, %v", gotCode, got, gotLines, gotErr)
				}
				if variant == "pending-record" && (len(got) != 1 || got[0].Path != f.exempt || !strings.Contains(got[0].Message, "check-pending")) {
					t.Errorf("pending record should affect only its card: %+v", got)
				}
			}
		})
	}
}

func scanError(err error) string {
	if err == nil {
		return ""
	}
	return err.Error()
}

func listedScanFixtureNames(t *testing.T, root string) []string {
	t.Helper()
	entries, err := fs.ListDirectory(root, control(root, "groups", reviewControlGroup, "runs"))
	if err != nil {
		t.Fatal(err)
	}
	names := make([]string, 0, len(entries))
	for _, entry := range entries {
		names = append(names, reviewRunName(entry.Name))
	}
	return names
}

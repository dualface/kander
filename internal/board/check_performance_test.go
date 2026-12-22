package board

import (
	"context"
	"database/sql"
	"fmt"
	"path/filepath"
	"strings"
	"testing"
)

func BenchmarkCheckHistory(b *testing.B) {
	store, err := OpenStore(filepath.Join(b.TempDir(), ProjectStoreFilename))
	if err != nil {
		b.Fatal(err)
	}
	defer store.Close()
	const target = "20261221-current-task"
	err = store.Write(b.Context(), func(tx *Tx) error {
		for i := range 745 {
			text := testCardSpec("History", fmt.Sprintf("20261221-sample-%d-group", i/5))
			if i >= 5 && i%5 == 0 {
				text = setPrerequisites(text, fmt.Sprintf("20261221-sample-%d-group", i/5-1))
			}
			if err := tx.PutTaskRaw(fmt.Sprintf("20261221-history-%d-task", i), "done", 1, "seed", true, text, "null"); err != nil {
				return err
			}
		}
		return tx.PutTaskRaw(target, "backlog", 1, "seed", false, testCardSpec("Current", ""), "null")
	})
	if err != nil {
		b.Fatal(err)
	}
	for _, mode := range []struct {
		name string
		ids  []string
		all  bool
	}{{"default", nil, false}, {"one", []string{target}, false}, {"all", nil, true}} {
		b.Run(mode.name, func(b *testing.B) {
			b.ReportAllocs()
			for b.Loop() {
				err := store.Read(b.Context(), func(r *ReadTx) error {
					code, out, diagnostics, _, err := r.CheckBoard(mode.ids, mode.all)
					if code != 0 || len(diagnostics) != 0 {
						b.Fatalf("%s %v", out, diagnostics[:min(3, len(diagnostics))])
					}
					return err
				})
				if err != nil {
					b.Fatal(err)
				}
			}
		})
	}
}

type checkDocumentReads struct {
	storeQueryRunner
	reads map[string]int
}

func (q checkDocumentReads) QueryRowContext(ctx context.Context, query string, args ...any) *sql.Row {
	if len(args) == 2 {
		if path, ok := args[1].(string); ok {
			q.reads[path]++
		}
	}
	return q.storeQueryRunner.QueryRowContext(ctx, query, args...)
}

func TestCheckReadsReviewEvidenceOncePerSnapshot(t *testing.T) {
	root := memBoard(t)
	ids := []string{gateCard(t, root, "check-reader")}
	gatePlan(t, root, ids, archiveRequirements())
	run := receiverRun(t, root, archiveInput(ids, "reader", "PMQA"), "No findings.\n")
	original := "runs/" + run.RunID + "/originals/output.raw"
	card := "reviews/" + run.RunID + "/output.raw"
	err := testStoreRead(root, func(r *ReadTx) error {
		q := checkDocumentReads{r.q, map[string]int{}}
		r.q = q
		code, _, issues, _, err := r.CheckBoard(nil, true)
		if err != nil {
			return err
		}
		if code != 0 {
			t.Fatalf("valid evidence rejected: %v", issues)
		}
		for _, path := range []string{reviewRunName(run.RunID), original, card} {
			if q.reads[path] != 1 {
				t.Errorf("%s read %d times", path, q.reads[path])
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	if err := testStoreWrite(root, func(tx *Tx) error { return tx.PutDocumentNoBump(ids[0], card, []byte("changed")) }); err != nil {
		t.Fatal(err)
	}
	code, _, issues, err := CheckBoard(root, ids, false)
	if err != nil || code != 1 || !strings.Contains(strings.Join(issues, " "), "output.raw: hash mismatch") {
		t.Fatalf("changed evidence: %v %v %v", err, code, issues)
	}
}

func TestCheckHandoffDependencyScope(t *testing.T) {
	root := memBoard(t)
	tail := makeReadyTodoCard(t, root, "check-tail", nil)
	external := makeReadyTodoCard(t, root, "check-dependent", func(text string) string { return setPrerequisites(text, tail.Entry.TaskID) })
	head := makeReadyTodoCard(t, root, "check-head", func(text string) string {
		return setPrerequisites(setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID), external.Entry.TaskID)
	})
	check := func(want string) {
		t.Helper()
		code, _, issues, err := CheckBoard(root, []string{head.Entry.TaskID}, false)
		if err != nil || code != 1 || !strings.Contains(strings.Join(issues, " "), want) {
			t.Fatalf("want %q, got %d %v %v", want, code, issues, err)
		}
	}
	check(external.Entry.TaskID + " -> ")
	makeReadyTodoCard(t, root, "check-second", func(text string) string { return setHeaderField(text, FieldHandoffTo, tail.Entry.TaskID) })
	check("check-second-task")
	makeReadyTodoCard(t, root, "check-non-tail", func(text string) string { return setPrerequisites(text, head.Entry.TaskID) })
	check("check-non-tail-task")
}

func TestCheckMissingGroupHistory(t *testing.T) {
	store, err := OpenStore(filepath.Join(t.TempDir(), ProjectStoreFilename))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	const missing = "20261221-retired-group"
	const count = 745
	spec := setPrerequisites(testCardSpec("History", ""), missing)
	err = store.Write(t.Context(), func(tx *Tx) error {
		for i := range count {
			if err := tx.PutTaskRaw(fmt.Sprintf("20261221-history-%d-task", i), "done", 1, "seed", true, spec, "null"); err != nil {
				return err
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	err = store.Read(t.Context(), func(r *ReadTx) error {
		code, _, diagnostics, _, err := r.CheckBoard(nil, true)
		if code != 1 || len(diagnostics) != count {
			t.Fatalf("code %d, %d diagnostics", code, len(diagnostics))
		}
		for _, message := range diagnostics {
			if !strings.Contains(message, missing) {
				t.Fatal(message)
			}
		}
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
}

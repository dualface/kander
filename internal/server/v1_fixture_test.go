package server

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/board"
)

func v1InitDir(t *testing.T, dir string) {
	t.Helper()
	for _, state := range board.States {
		if err := os.MkdirAll(filepath.Join(dir, state), 0o755); err != nil {
			t.Fatal(err)
		}
	}
}

func v1WriteFromStore(t *testing.T, store *board.Store, dir string) {
	t.Helper()
	v1InitDir(t, dir)
	if err := store.Read(t.Context(), func(r *board.ReadTx) error {
		rows, _, err := r.ListTasks(board.TaskListQuery{}, nil)
		if err != nil {
			return err
		}
		for _, row := range rows {
			id := row.Summary.TaskID
			docs, err := r.ListDocuments(id)
			if err != nil {
				return err
			}
			for _, doc := range docs {
				data, ok, err := r.ReadDocument(id, doc)
				if err != nil || !ok {
					if err != nil {
						return err
					}
					continue
				}
				dst := filepath.Join(dir, row.Summary.State, id, filepath.FromSlash(doc))
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(dst, data, 0o600); err != nil {
					return err
				}
			}
			ver := map[string]any{
				"schema":          1,
				"task_id":         id,
				"revision":        row.Revision,
				"operation_id":    row.OperationID,
				"contract_frozen": row.ContractFrozen,
			}
			verBytes, err := json.MarshalIndent(ver, "", "  ")
			if err != nil {
				return err
			}
			verDst := filepath.Join(dir, ".kander", "versions", id+".json")
			if err := os.MkdirAll(filepath.Dir(verDst), 0o755); err != nil {
				return err
			}
			if err := os.WriteFile(verDst, append(verBytes, '\n'), 0o600); err != nil {
				return err
			}
		}
		lockDst := filepath.Join(dir, ".kander", "locks", "board.lock")
		if err := os.MkdirAll(filepath.Dir(lockDst), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(lockDst, nil, 0o600); err != nil {
			return err
		}
		groups, err := r.ListGroupIDs()
		if err != nil {
			return err
		}
		for _, g := range groups {
			paths, err := r.ListGroupDocuments(g, "")
			if err != nil {
				return err
			}
			for _, p := range paths {
				data, ok, err := r.ReadGroupDocument(g, p)
				if err != nil || !ok {
					if err != nil {
						return err
					}
					continue
				}
				dst := filepath.Join(dir, ".kander", "groups", g, filepath.FromSlash(p))
				if err := os.MkdirAll(filepath.Dir(dst), 0o755); err != nil {
					return err
				}
				if err := os.WriteFile(dst, data, 0o600); err != nil {
					return err
				}
			}
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

func applyV1SnapForTest(tx *board.Tx, snap board.V1DirectorySnapshot) error {
	for id, card := range snap.Cards {
		rev := max(card.Revision, uint64(1))
		if err := tx.PutTaskRaw(id, card.State, rev, card.OperationID, card.ContractFrozen, card.Spec, "null"); err != nil {
			return err
		}
		for docPath, data := range card.Documents {
			if docPath == "spec.md" {
				continue
			}
			if err := tx.PutDocumentNoBump(id, docPath, data); err != nil {
				return err
			}
		}
	}
	for rel, data := range snap.SharedFiles {
		rest, ok := strings.CutPrefix(rel, ".kander/groups/")
		if !ok {
			continue
		}
		g, p, ok := strings.Cut(rest, "/")
		if !ok || g == "" || p == "" {
			continue
		}
		if err := tx.PutGroupDocument(g, p, data); err != nil {
			return err
		}
	}
	return nil
}

func v1WithStore(t *testing.T, dir string, fn func(*board.Tx) error) {
	t.Helper()
	v1InitDir(t, dir)
	store, err := board.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	snap, err := board.ReadV1Directory(t.Context(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write(t.Context(), func(tx *board.Tx) error {
		if len(snap.Cards) > 0 || len(snap.SharedFiles) > 0 {
			if err := applyV1SnapForTest(tx, snap); err != nil {
				return err
			}
		}
		return fn(tx)
	}); err != nil {
		t.Fatal(err)
	}
	for _, state := range board.States {
		_ = os.RemoveAll(filepath.Join(dir, state))
	}
	_ = os.RemoveAll(filepath.Join(dir, ".kander", "groups"))
	v1WriteFromStore(t, store, dir)
}

func v1NewTask(t *testing.T, dir, kind, slug, title, lang string, large bool) string {
	t.Helper()
	v1InitDir(t, dir)
	store, err := board.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	var id string
	if err := store.Write(t.Context(), func(tx *board.Tx) error {
		s, err := tx.NewTask(board.NewTaskInput{Kind: kind, Slug: slug, Title: title, Language: lang, Large: large})
		if err != nil {
			return err
		}
		id = s.Entry.TaskID
		return nil
	}); err != nil {
		t.Fatal(err)
	}
	v1WriteFromStore(t, store, dir)
	return id
}

func v1ReadCardSpec(t *testing.T, dir, id string) string {
	t.Helper()
	snap, err := board.ReadV1Directory(t.Context(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	card, ok := snap.Cards[id]
	if !ok {
		t.Fatalf("missing card %s in %s", id, dir)
	}
	return card.Spec
}

func v1ReadReviewOriginal(t *testing.T, dir, runID, name string) []byte {
	t.Helper()
	p := filepath.Join(dir, ".kander", "groups", "00000000-review-archive-group", "runs", runID, "originals", filepath.FromSlash(name))
	data, err := os.ReadFile(p)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func v1CheckForImport(t *testing.T, dir string) {
	t.Helper()
	store, err := board.OpenMemory()
	if err != nil {
		t.Fatal(err)
	}
	defer func() { _ = store.Close() }()
	snap, err := board.ReadV1Directory(t.Context(), dir, nil)
	if err != nil {
		t.Fatal(err)
	}
	if err := store.Write(t.Context(), func(tx *board.Tx) error {
		return applyV1SnapForTest(tx, snap)
	}); err != nil {
		t.Fatal(err)
	}
	if err := store.Read(t.Context(), func(r *board.ReadTx) error {
		checked, err := r.CheckBoardForImportProblems()
		if err != nil {
			return err
		}
		if len(checked.Blocking) > 0 {
			t.Fatalf("v1 import check failed: %v", strings.Join(checked.Blocking, "; "))
		}
		return nil
	}); err != nil {
		t.Fatal(err)
	}
}

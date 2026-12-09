package board

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

func TestJournalReplayAcrossMemberMoves(t *testing.T) {
	for _, cut := range []string{"prepared", "file-written", "entry-renamed", "version-written", "journal-committed-phase"} {
		t.Run(cut, func(t *testing.T) {
			root := tempBoard(t)
			dir := transactionCard(t, root, "replay-dir", true)
			peer := transactionCard(t, root, "replay-peer", false)
			oldData := []byte{}
			newData := []byte{0, 0xff, 0xfe, 42}
			if err := os.WriteFile(filepath.Join(dir.Entry.Path, "artifact.bin"), oldData, 0o600); err != nil {
				t.Fatal(err)
			}
			scope := LockScope{Tasks: []string{dir.Entry.TaskID, peer.Entry.TaskID}, ExclusiveBoard: true}
			stop := errors.New("interrupt publication")
			err := withTransactionCheckpoint(t.Context(), root, scope, func(at string) error {
				if at == cut {
					return stop
				}
				return nil
			}, func(tx *Transaction) error {
				for _, s := range []Snapshot{dir, peer} {
					if err := tx.Put(s.Entry.TaskID, "spec.md", s.Text+"\nupdated\n"); err != nil {
						return err
					}
					if err := tx.Relocate(s.Entry.TaskID, "todo"); err != nil {
						return err
					}
				}
				return tx.PutBytes(dir.Entry.TaskID, "artifact.bin", newData)
			})
			if !errors.Is(err, stop) {
				t.Fatalf("did not interrupt at %s: %v", cut, err)
			}
			pending, err := PendingOperationIDs(root)
			if err != nil {
				t.Fatal(err)
			}
			ids := pending.Prepared
			if cut == "journal-committed-phase" {
				if len(ids) != 0 {
					t.Fatalf("committed transaction still prepared: %v", ids)
				}
				ids = pending.Unpartitioned
			}
			if len(ids) != 1 {
				t.Fatalf("missing interrupted operation: %+v", pending)
			}
			if cut != "journal-committed-phase" {
				nextCut := map[string]string{"prepared": "file-written", "file-written": "entry-renamed",
					"entry-renamed": "version-written", "version-written": "revision"}[cut]
				checkMemberMoveCut(t, root, cut, ids[0], dir, peer)
				file := journalFile{name: ids[0] + ".json", partition: "pending"}
				r, err := readJournalRecord(root, file)
				if err != nil {
					t.Fatal(err)
				}
				// Resume using only the on-disk record. The publication holds no
				// locks now and this isolated board has no other users.
				err = applyRecordWithCheckpoint(root, file.path(root), &r, func(at string) error {
					if at == nextCut {
						return stop
					}
					return nil
				})
				if !errors.Is(err, stop) {
					t.Fatalf("second cut %s after %s: %v", nextCut, cut, err)
				}
				checkMemberMoveCut(t, root, nextCut, ids[0], dir, peer)
			}
			for range 2 {
				if err := RecoverTransactions(root); err != nil {
					t.Fatal(err)
				}
				for _, before := range []Snapshot{dir, peer} {
					after := transactionSnapshot(t, root, before.Entry.TaskID)
					if after.Text != before.Text+"\nupdated\n" || after.Entry.State != "todo" ||
						after.OperationID != ids[0] || after.Revision != before.Revision+1 {
						t.Fatalf("replayed %s into %s, revision %d, operation %s", before.Entry.TaskID, after.Entry.State, after.Revision, after.OperationID)
					}
					v, err := readVersion(root, before.Entry.TaskID)
					if err != nil || !v.ContractFrozen {
						t.Fatalf("contract freeze after replay: %+v, %v", v, err)
					}
					if _, err := os.Stat(before.Entry.Path); !errors.Is(err, os.ErrNotExist) {
						t.Fatalf("source after replay: %v", err)
					}
				}
				b, err := os.ReadFile(filepath.Join(root, "todo", dir.Entry.TaskID, "artifact.bin"))
				if err != nil || !slices.Equal(b, newData) {
					t.Fatalf("replayed attachment = %x, %v", b, err)
				}
			}
		})
	}
}

func checkMemberMoveCut(t *testing.T, root, cut, op string, first, second Snapshot) {
	t.Helper()
	moved := map[string]int{"entry-renamed": 1, "version-written": 2, "revision": 2}[cut]
	advanced := 0
	for i, card := range []Snapshot{first, second} {
		want := card.Entry.Path
		other := filepath.Join(root, "todo", filepath.Base(want))
		if i < moved {
			want, other = other, want
		}
		if _, err := os.Stat(other); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected duplicate at %s, cut %s: %v", other, cut, err)
		}
		if card.Entry.IsDirectory() {
			want = filepath.Join(want, "spec.md")
		}
		data, err := os.ReadFile(want)
		text := card.Text
		if cut != "prepared" && (cut != "file-written" || i == 0) {
			text += "\nupdated\n"
		}
		if err != nil || string(data) != text {
			t.Fatalf("member %s bytes at %s: %v", card.Entry.TaskID, cut, err)
		}
		v, err := readVersion(root, card.Entry.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		if v.Revision == card.Revision+1 && v.OperationID == op && v.ContractFrozen {
			advanced++
		} else if v.Revision != card.Revision || v.OperationID != card.OperationID {
			t.Fatalf("partial revision at %s: %+v", cut, v)
		}
	}
	if want := map[string]int{"version-written": 1, "revision": 2}[cut]; advanced != want {
		t.Fatalf("%d revisions advanced at %s, want %d", advanced, cut, want)
	}
}

// A current writer requires directory cards, but a prepared legacy journal
// may still refer to a flat card that was already renamed before a crash.
func TestJournalReplayLegacyRelocation(t *testing.T) {
	const id = "20260101-flat-replay-task"
	before, staged := "# Legacy\n", "# Reviewed\n"
	for _, tc := range []struct {
		name, observed, versionOwner string
		success                      bool
	}{
		{"target matches", staged, "", true},
		{"target changed", "# Different\n", "", false},
		{"published by this operation", staged, "move-flat", true},
		{"published by another operation", staged, "other-move", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			root := tempBoard(t)
			source := filepath.Join("backlog", id+".md")
			target := filepath.Join("todo", id+".md")
			writeCard(t, root, "todo", id, tc.observed)
			if err := ensureControl(root); err != nil {
				t.Fatal(err)
			}
			if tc.versionOwner != "" {
				v := versionRecord{Revision: 1, OperationID: tc.versionOwner, ContractFrozen: true}
				if err := writeJSON(root, control(root, "versions", id+".json"), v, false); err != nil {
					t.Fatal(err)
				}
			}
			r := OperationRecord{Schema: 1, ID: "move-flat", Phase: "prepared",
				Revisions: map[string]uint64{id: 1}, Files: []FileChange{{Path: source, Before: &before, After: staged}},
				Entries: []EntryChange{{From: source, To: target, Kind: "small", Text: staged}}}
			if err := writeOperation(root, control(root, "operations", "pending", r.ID+".json"), r, false); err != nil {
				t.Fatal(err)
			}
			err := RecoverTransactions(root)
			var conflict *Error
			if tc.success && err != nil || !tc.success && (!errors.As(err, &conflict) || conflict.Code != "board.transaction_conflict") {
				t.Fatalf("recover returned %v", err)
			}
			v, err := readVersion(root, id)
			if err != nil {
				t.Fatal(err)
			}
			wantOwner := tc.versionOwner
			if tc.success {
				wantOwner = r.ID
			}
			if v.OperationID != wantOwner || (v.Revision == 1) != (wantOwner != "") {
				t.Fatalf("unexpected version after recovery: %+v", v)
			}
			b, err := os.ReadFile(filepath.Join(root, target))
			if err != nil || string(b) != tc.observed {
				t.Fatalf("recovery changed destination: %q, %v", b, err)
			}
			if _, err := os.Stat(filepath.Join(root, source)); !errors.Is(err, os.ErrNotExist) {
				t.Fatalf("source after replay: %v", err)
			}
		})
	}
}

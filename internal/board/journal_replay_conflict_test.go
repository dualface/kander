package board

import (
	"errors"
	"os"
	"path/filepath"
	"slices"
	"testing"
)

// Version preflight precedes all writes. File conflicts stop the ordered loop
// at the first incompatible image, retaining any preceding successful write.
func TestJournalReplayConflictOrder(t *testing.T) {
	for _, invalidVersions := range []bool{false, true} {
		name := "ordered-files"
		if invalidVersions {
			name = "unordered-version-preflight"
		}
		t.Run(name, func(t *testing.T) {
			root := tempBoard(t)
			cards := []Snapshot{transactionCard(t, root, "first-replay", true), transactionCard(t, root, "second-replay", true)}
			ids := []string{cards[0].Entry.TaskID, cards[1].Entry.TaskID}
			names := []string{"first.md", "second.md", "third.md", "fourth.md"}
			path := func(i int) string { return filepath.Join(cards[i%2].Entry.Path, names[i]) }
			stop := errors.New("prepared")
			err := withTransactionCheckpoint(t.Context(), root, LockScope{Tasks: ids}, func(at string) error {
				if at == "prepared" {
					return stop
				}
				return nil
			}, func(tx *Transaction) error {
				for i, name := range names {
					if err := tx.Put(ids[i%2], name, "journal"); err != nil {
						return err
					}
				}
				return nil
			})
			if !errors.Is(err, stop) {
				t.Fatalf("prepare two-card transaction: %v", err)
			}
			for _, i := range []int{1, 2} {
				if err := os.WriteFile(path(i), []byte("external"), 0o600); err != nil {
					t.Fatal(err)
				}
			}
			allowedErrors := []string{}
			if invalidVersions {
				for _, c := range cards {
					v := versionRecord{Revision: c.Revision + 1, OperationID: "other"}
					if err := writeJSON(root, control(root, "versions", c.Entry.TaskID+".json"), v, true); err != nil {
						t.Fatal(err)
					}
					allowedErrors = append(allowedErrors, kanbanError("board.transaction_conflict", c.Entry.TaskID).Message)
				}
			} else {
				rel, err := filepath.Rel(root, path(1))
				if err != nil {
					t.Fatal(err)
				}
				allowedErrors = append(allowedErrors, kanbanError("board.transaction_conflict", rel).Message)
			}
			for range 2 {
				var refusal *Error
				if err := RecoverTransactions(root); !errors.As(err, &refusal) ||
					refusal.Code != "board.transaction_conflict" || !slices.Contains(allowedErrors, refusal.Message) {
					t.Fatalf("unexpected first refusal: %v, allowed %v", err, allowedErrors)
				}
				for i, name := range names {
					data, err := os.ReadFile(path(i))
					switch {
					case i == 3 || i == 0 && invalidVersions:
						if !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("%s should remain absent: %q, %v", name, data, err)
						}
					case i == 0:
						if err != nil || string(data) != "journal" {
							t.Fatalf("earlier write %s: %q, %v", name, data, err)
						}
					default:
						if err != nil || string(data) != "external" {
							t.Fatalf("conflicted file %s: %q, %v", name, data, err)
						}
					}
				}
				for _, c := range cards {
					want, owner := c.Revision, c.OperationID
					if invalidVersions {
						want, owner = want+1, "other"
					}
					v, err := readVersion(root, c.Entry.TaskID)
					if err != nil || v.Revision != want || v.OperationID != owner {
						t.Fatalf("refusal changed version of %s: %+v, %v", c.Entry.TaskID, v, err)
					}
				}
			}
		})
	}
}

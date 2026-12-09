package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http"
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

// Exercise the board and receipt producers together. The normal joint review
// endpoint does not relocate its members; the journal accepts both effects.
func TestJournalMovesTwoMembersWithOriginalReceipt(t *testing.T) {
	for _, cut := range []string{"prepared", "file-written", "entry-renamed", "version-written", "journal-committed-phase"} {
		t.Run(cut, func(t *testing.T) { checkJointMoveCut(t, cut) })
	}
}

func checkJointMoveCut(t *testing.T, cut string) {
	t.Helper()
	data := t.TempDir()
	s, httpServer, remote := openCreationServer(t, data, time.Now)
	defer func() { httpServer.Close(); _ = s.Close() }()
	p, err := s.project(remote.ID())
	if err != nil {
		t.Fatal(err)
	}
	var cards []api.Task
	var ids []string
	for _, slug := range []string{"moved-first", "moved-second"} {
		c, err := remote.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: slug, Title: "Move member", Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		cards = append(cards, c)
		ids = append(ids, c.TaskID)
	}
	const op = "test-joint-relocation"
	scope := receiptScope{key: "same-joint-key"}
	s.InterruptBoardPublication(cut)
	var interrupted error
	var result []api.Task
	run := func() outcome {
		interrupted = p.boardTransaction(board.LockScope{Tasks: ids, Groups: []string{serviceGroup}, ExclusiveBoard: true}, func(tx *board.Transaction) error {
			for _, c := range cards {
				if err := tx.Put(c.TaskID, "spec.md", c.Text+"\nUpdated\n"); err != nil {
					return err
				}
				if err := tx.Relocate(c.TaskID, "todo"); err != nil {
					return err
				}
			}
			return nil
		}, board.TransactionExtension{After: func(tx *board.Transaction) error {
			for _, id := range ids {
				card, err := p.taskFromTransaction(tx, id, nil)
				if err != nil {
					return err
				}
				result = append(result, card)
			}
			return p.stageOperationReceipt(tx, scope, op, ids, result)
		}})
		return outcome{status: http.StatusOK, body: result, err: interrupted}
	}
	applied := func() (outcome, bool) { return outcome{}, false }
	if err := p.lockBoard(); err != nil {
		t.Fatal(err)
	}
	first := p.idempotent(scope, op, ids, run, applied)
	p.unlockBoard()
	if !errors.Is(interrupted, errInterruptedPublication) {
		t.Fatalf("transaction did not reach %s: %v", cut, interrupted)
	}
	early := cut == "prepared" || cut == "file-written"
	if early && !errors.Is(first.err, errInterruptedPublication) {
		t.Fatalf("premature receipt at %s: %v", cut, first)
	}
	httpServer.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	pending, err := board.PendingOperationIDs(p.board)
	operations := pending.Prepared
	if cut == "journal-committed-phase" {
		operations = pending.Unpartitioned
	}
	if err != nil || len(operations) != 1 {
		t.Fatalf("pending operation at %s: %v %v", cut, pending, err)
	}
	id := operations[0]
	raw, err := os.ReadFile(filepath.Join(p.board, ".kander", "operations", "pending", id+".json"))
	if err != nil {
		t.Fatal(err)
	}
	var record board.OperationRecord
	if err := json.Unmarshal(raw, &record); err != nil || len(record.Files) != 3 || len(record.Entries) != 2 || len(record.Revisions) != 2 {
		t.Fatalf("unexpected relocation record at %s: %s, %v", cut, raw, err)
	}
	advanced := 0
	moved := map[string]int{"entry-renamed": 1, "version-written": 2, "journal-committed-phase": 2}[cut]
	for i, card := range cards {
		var version struct {
			Revision    uint64
			OperationID string `json:"operation_id"`
		}
		b, err := os.ReadFile(filepath.Join(p.board, ".kander", "versions", card.TaskID+".json"))
		if err != nil || json.Unmarshal(b, &version) != nil {
			t.Fatalf("version of %s: %s, %v", card.TaskID, b, err)
		}
		switch {
		case version.Revision == card.Revision+1 && version.OperationID == id:
			advanced++
		case version.Revision == card.Revision && version.OperationID == card.OperationID:
		default:
			t.Fatalf("unexpected version of %s: %s", card.TaskID, b)
		}
		column, absent := "backlog", "todo"
		if i < moved {
			column, absent = absent, column
		}
		doc := filepath.Join(p.board, column, card.TaskID, "spec.md")
		want := card.Text
		if !early || cut == "file-written" && i == 0 {
			want += "\nUpdated\n"
		}
		if data, err := os.ReadFile(doc); err != nil || string(data) != want {
			t.Fatalf("partial move at %s: %v", doc, err)
		}
		if _, err := os.Stat(filepath.Join(p.board, absent, card.TaskID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected second entry of %s: %v", card.TaskID, err)
		}
	}
	wantAdvanced := map[string]int{"version-written": 1, "journal-committed-phase": 2}[cut]
	if advanced != wantAdvanced {
		t.Fatalf("advanced %d versions at %s, want %d", advanced, cut, wantAdvanced)
	}
	f := record.Files[2]
	receiptPath := filepath.Join(p.root, scope.receipt(op).rel())
	if filepath.Join(p.board, f.Path) != receiptPath || f.Before == nil {
		t.Fatalf("receipt not staged in joint operation: %s", f.Path)
	}
	originalFile := []byte(f.After)
	var original receipt
	if err := json.Unmarshal(originalFile, &original); err != nil || original.Key != scope.key || original.Status != receiptDone || original.Operation != op {
		t.Fatalf("invalid staged receipt: %s, %v", originalFile, err)
	}
	checkReceipt := func(want []byte) {
		t.Helper()
		b, err := os.ReadFile(receiptPath)
		if err != nil || !bytes.Equal(b, want) {
			t.Fatalf("receipt at %s differs from journal: %v", cut, err)
		}
	}
	if early {
		checkReceipt([]byte(*f.Before))
	} else {
		checkReceipt(originalFile)
	}
	checkAnswer := func(out outcome) {
		t.Helper()
		b, ok := out.body.(json.RawMessage)
		if out.err != nil || out.status != http.StatusOK || !ok || !bytes.Equal(b, original.Body) {
			t.Fatalf("changed original receipt: %d %v", out.status, out.err)
		}
	}
	if !early {
		checkAnswer(first)
	}
	s, httpServer, remote = openCreationServer(t, data, time.Now)
	p, err = s.project(remote.ID())
	if err != nil {
		t.Fatal(err)
	}
	for range 2 {
		if err := p.lockBoard(); err != nil {
			t.Fatal(err)
		}
		out := p.idempotent(scope, op, ids, func() outcome {
			t.Error("replayed request executed again")
			return outcome{}
		}, applied)
		p.unlockBoard()
		checkAnswer(out)
		checkReceipt(originalFile)
		for i, c := range cards {
			after, err := remote.Show(t.Context(), c.TaskID)
			if err != nil || after.State != "todo" || after.Revision != c.Revision+1 || after.OperationID != id ||
				after.Text != c.Text+"\nUpdated\n" || result[i].OperationID != id || result[i].Revision != after.Revision {
				t.Fatalf("recovered member %s: %s/r%d %s, %v", c.TaskID, after.State, after.Revision, after.OperationID, err)
			}
		}
	}
}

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
	s.InterruptBoardPublication("entry-renamed")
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
	if !errors.Is(interrupted, errInterruptedPublication) || first.err != nil || first.status != http.StatusOK {
		t.Fatalf("first rename cut: transaction %v, receipt %d %v", interrupted, first.status, first.err)
	}
	httpServer.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	pending, err := board.PendingOperationIDs(p.board)
	if err != nil || len(pending.Prepared) != 1 {
		t.Fatalf("expected one prepared operation: %v %v", pending, err)
	}
	id := pending.Prepared[0]
	for i, card := range cards {
		var version struct {
			Revision    uint64
			OperationID string `json:"operation_id"`
		}
		b, err := os.ReadFile(filepath.Join(p.board, ".kander", "versions", card.TaskID+".json"))
		if err != nil || json.Unmarshal(b, &version) != nil || version.Revision != card.Revision || version.OperationID != card.OperationID {
			t.Fatalf("first rename published a version for %s: %s, %v", card.TaskID, b, err)
		}
		column, absent := "backlog", "todo"
		if i == 0 {
			column, absent = absent, column
		}
		doc := filepath.Join(p.board, column, card.TaskID, "spec.md")
		if data, err := os.ReadFile(doc); err != nil || string(data) != card.Text+"\nUpdated\n" {
			t.Fatalf("partial move at %s: %v", doc, err)
		}
		if _, err := os.Stat(filepath.Join(p.board, absent, card.TaskID)); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("unexpected second entry of %s: %v", card.TaskID, err)
		}
	}
	storedReceipt := func() (receipt, []byte) {
		t.Helper()
		b, err := os.ReadFile(filepath.Join(p.root, scope.receipt(op).rel()))
		if err != nil {
			t.Fatal(err)
		}
		var r receipt
		if err := json.Unmarshal(b, &r); err != nil || r.Key != scope.key || r.Status != receiptDone || r.Operation != op {
			t.Fatalf("staged receipt: %v, %s", err, b)
		}
		return r, b
	}
	original, originalFile := storedReceipt()
	checkAnswer := func(out outcome) {
		t.Helper()
		b, ok := out.body.(json.RawMessage)
		if out.err != nil || out.status != http.StatusOK || !ok || !bytes.Equal(b, original.Body) {
			t.Fatalf("changed original receipt: %d %v", out.status, out.err)
		}
	}
	checkAnswer(first)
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
		if _, b := storedReceipt(); !bytes.Equal(b, originalFile) {
			t.Fatal("recovery rewrote the original receipt")
		}
		for i, c := range cards {
			after, err := remote.Show(t.Context(), c.TaskID)
			if err != nil || after.State != "todo" || after.Revision != c.Revision+1 || after.OperationID != id ||
				after.Text != c.Text+"\nUpdated\n" || result[i].OperationID != id || result[i].Revision != after.Revision {
				t.Fatalf("recovered member %s: %s/r%d %s, %v", c.TaskID, after.State, after.Revision, after.OperationID, err)
			}
		}
	}
}

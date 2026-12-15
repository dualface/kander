package server

import (
	"encoding/json"
	"net/http"
	"path/filepath"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
)

func openReceiptUnitProject(t *testing.T) *project {
	t.Helper()
	dir := t.TempDir()
	store, err := board.OpenStore(filepath.Join(dir, board.ProjectStoreFilename))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = store.Close() })
	return &project{root: dir, store: store}
}

func TestFinishPreservesTheResponseCommittedByTheDomainTransaction(t *testing.T) {
	p := openReceiptUnitProject(t)
	pending := receipt{Key: "operation", Operation: "producer", Digest: "request-digest", Status: receiptPending}
	committed := pending
	committed.Status, committed.HTTP, committed.Body = receiptDone, http.StatusOK, json.RawMessage(`{"revision":12,"observed_at":"committed-time"}`)
	at := receiptScope{key: pending.Key}.receipt(pending.Operation)
	if err := p.writeReceipt(at, committed); err != nil {
		t.Fatal(err)
	}
	out := p.finish(at, pending, outcome{status: http.StatusOK, body: map[string]any{"revision": 12, "observed_at": "later-time"}})
	if out.err != nil || out.status != http.StatusOK {
		t.Fatalf("finish: %+v", out)
	}
	raw, ok := out.body.(json.RawMessage)
	if !ok || string(raw) != string(committed.Body) {
		t.Fatalf("transaction result was replaced: %s", raw)
	}
	stored, found, err := p.readReceipt(at.key())
	if err != nil || !found || string(stored.Body) != string(committed.Body) {
		t.Fatalf("committed response was rewritten: %+v %v", stored, err)
	}
}

func TestPendingBoardRecoveryDoesNotPoisonTheOperationReceipt(t *testing.T) {
	p := openReceiptUnitProject(t)
	original := receipt{Schema: receiptSchema, Key: "pending-operation", Operation: "new", Digest: "original-digest", Status: receiptPending}
	at := receiptScope{key: original.Key}.receipt(original.Operation)
	if err := p.writeReceipt(at, original); err != nil {
		t.Fatal(err)
	}
	out := p.finish(at, original, outcome{err: &board.Error{Code: "board.transaction_pending", Message: "recovery required"}})
	if out.err == nil || asAPIError(out.err).Code != api.CodeNotReady || asAPIError(out.err).Status != http.StatusServiceUnavailable {
		t.Fatalf("pending recovery was cached as a domain rejection: %+v", out)
	}
	after, found, err := p.readReceipt(at.key())
	if err != nil || !found || !reflect.DeepEqual(original, after) {
		t.Fatalf("pending receipt changed: %+v %v", after, err)
	}
}

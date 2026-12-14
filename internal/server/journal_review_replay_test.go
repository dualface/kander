package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// A normal two-holder review writes both cards and the HTTP result in one
// operation. Inspect the actual prepared record before opening the service
// again. The separate board fixture covers directory renames in a transaction.
func TestJointReviewReceiptAcrossJournalCuts(t *testing.T) {
	for _, cut := range []string{"prepared", "file-written", "files", "version-written", "journal-committed-phase"} {
		t.Run(cut, func(t *testing.T) {
			w := newCoordWorld(t)
			before := w.revisions()
			proof := w.proof()
			plan := w.plan("journal-review", notApplicable(), "N/A", "N/A")
			root, err := w.f.srv.BoardRoot(w.coordinator.ID())
			if err != nil {
				t.Fatal(err)
			}
			// The ordinary handler can return the durable result while the index
			// is still behind. Reopening will also rebuild the index.
			raw := httptest.NewServer(w.f.srv.Handler())
			t.Cleanup(raw.Close)
			cl, err := client.New(raw.URL, "coordinator")
			if err != nil {
				t.Fatal(err)
			}
			cl.Retries = 0
			w.f.srv.InterruptBoardPublication(cut)
			const key = "joint-review-after-crash"
			first, err := cl.Project(w.coordinator.ID()).ReviewPlan(t.Context(), key, plan, proof)
			published := cut != "prepared" && cut != "file-written"
			if published && err != nil || !published && !api.IsCode(err, api.CodeInternal) {
				t.Fatalf("first HTTP result at %s: %s, %v", cut, first, err)
			}
			raw.Close()
			w.f.stop()
			ids, err := board.PendingOperationIDs(root)
			if err != nil {
				t.Fatal(err)
			}
			operations := ids.Prepared
			if cut == "journal-committed-phase" {
				operations = ids.Unpartitioned
			}
			if len(operations) != 1 {
				t.Fatalf("pending record at %s: %+v", cut, ids)
			}
			op := operations[0]
			var record board.OperationRecord
			readCutJSON(t, filepath.Join(root, ".kander", "operations", "pending", op+".json"), &record)
			if len(record.Revisions) != 2 || record.ID != op {
				t.Fatalf("expected one joint operation, got %s %v", record.ID, record.Revisions)
			}
			written := 0
			nonOutboxFiles := 0
			var receiptFile board.FileChange
			for _, f := range record.Files {
				isOutbox := strings.Contains(filepath.ToSlash(f.Path), "/outbox/")
				if !isOutbox {
					nonOutboxFiles++
				}
				data, err := os.ReadFile(filepath.Join(root, f.Path))
				if err == nil && string(data) == f.After {
					if !isOutbox || cut != "journal-committed-phase" {
						written++
					}
				} else if isOutbox && cut == "journal-committed-phase" && errors.Is(err, os.ErrNotExist) {
					// Committed outbox files are drained into events.sqlite and unlinked in unlockBoard.
				} else if f.Before == nil && !errors.Is(err, os.ErrNotExist) || f.Before != nil && (err != nil || string(data) != *f.Before) {
					t.Fatalf("torn file %s at %s: %v", f.Path, cut, err)
				}
				if strings.Contains(filepath.ToSlash(f.Path), "/receipts/") {
					receiptFile = f
				}
			}
			wantFiles := len(record.Files)
			switch cut {
			case "prepared":
				wantFiles = 0
			case "file-written":
				wantFiles = 1
			case "journal-committed-phase":
				wantFiles = nonOutboxFiles
			}
			if written != wantFiles || receiptFile.Before == nil {
				t.Fatalf("%s: %d of %d files written, want %d and a staged receipt", cut, written, len(record.Files), wantFiles)
			}
			advanced := 0
			for _, id := range w.tasks {
				var v struct {
					Revision  uint64
					Operation string `json:"operation_id"`
				}
				readCutJSON(t, filepath.Join(root, ".kander", "versions", id+".json"), &v)
				switch {
				case v.Revision == before[id]+1 && v.Operation == op:
					advanced++
				case v.Revision == before[id] && v.Operation != op:
				default:
					t.Fatalf("unexpected partial version for %s: %+v", id, v)
				}
			}
			wantAdvanced := map[string]int{"version-written": 1, "journal-committed-phase": 2}[cut]
			if advanced != wantAdvanced {
				t.Fatalf("%d of two versions advanced at %s, want %d", advanced, cut, wantAdvanced)
			}
			if cut == "prepared" {
				// Interrupt the first recovery after some writes with a real
				// conflicting create. Remove only the injected file before retrying.
				block := record.Files[len(record.Files)-2]
				target := filepath.Join(root, block.Path)
				if block.Before != nil {
					t.Fatal("the selected recovery cut needs a new file")
				}
				if err := os.MkdirAll(filepath.Dir(target), 0o700); err != nil {
					t.Fatal(err)
				}
				if err := os.WriteFile(target, []byte("conflicting image"), 0o600); err != nil {
					t.Fatal(err)
				}
				var conflict *board.Error
				if err := board.RecoverTransactions(root); !errors.As(err, &conflict) || conflict.Code != "board.transaction_conflict" {
					t.Fatalf("expected interrupted replay: %v", err)
				}
				firstFile := record.Files[0]
				if got, err := os.ReadFile(filepath.Join(root, firstFile.Path)); err != nil || string(got) != firstFile.After {
					t.Fatalf("first recovery did not persist its prefix: %v", err)
				}
				if err := os.Remove(target); err != nil {
					t.Fatal(err)
				}
			}
			reopened := start(t, w.f.dir, w.f.clock).project("coordinator")
			var stored struct{ Body json.RawMessage }
			if err := json.Unmarshal([]byte(receiptFile.After), &stored); err != nil || len(stored.Body) == 0 {
				t.Fatalf("staged response: %v", err)
			}
			var response bytes.Buffer
			if err := json.Compact(&response, stored.Body); err != nil {
				t.Fatal(err)
			}
			for range 2 {
				retry, err := reopened.ReviewPlan(t.Context(), key, plan, proof)
				var compact bytes.Buffer
				if err != nil || json.Compact(&compact, retry) != nil || !bytes.Equal(compact.Bytes(), response.Bytes()) || published && !bytes.Equal(first, retry) {
					t.Fatalf("HTTP replay differs from the staged response: %s, %v", retry, err)
				}
				for _, id := range w.tasks {
					card, err := reopened.Show(t.Context(), id)
					if err != nil || card.Revision != before[id]+1 || card.OperationID != op {
						t.Fatalf("member %s after recovery: version %d, operation %s, %v", id, card.Revision, card.OperationID, err)
					}
				}
				for _, f := range record.Files {
					if strings.Contains(filepath.ToSlash(f.Path), "/outbox/") {
						if _, err := os.Stat(filepath.Join(root, f.Path)); !errors.Is(err, os.ErrNotExist) {
							t.Fatalf("drained outbox file %s still exists: %v", f.Path, err)
						}
						continue
					}
					got, err := os.ReadFile(filepath.Join(root, f.Path))
					if err != nil || string(got) != f.After {
						t.Fatalf("final bytes of %s: %v", f.Path, err)
					}
				}
			}
		})
	}
}

func readCutJSON(t *testing.T, path string, target any) {
	t.Helper()
	b, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	if err := json.Unmarshal(b, target); err != nil {
		t.Fatalf("read %s: %v", path, err)
	}
}

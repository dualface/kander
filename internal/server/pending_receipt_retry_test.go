package server

import (
	"bytes"
	"encoding/json"
	"errors"
	"maps"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strconv"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func writePrepared(t *testing.T, root string, changes ...board.FileChange) {
	t.Helper()
	record := board.OperationRecord{Schema: 1, ID: "0123456789abcdef0123456789abcdef", Phase: "prepared", Revisions: map[string]uint64{}, Groups: []string{serviceGroup}, Files: changes}
	dir := filepath.Join(root, ".kander", "operations", "pending")
	if err := os.MkdirAll(dir, 0o700); err != nil {
		t.Fatal(err)
	}
	data, err := json.MarshalIndent(record, "", "  ")
	if err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, record.ID+".json"), data, 0o600); err != nil {
		t.Fatal(err)
	}
}

// requestOnce avoids transport retries and retains the exact HTTP answer.
func requestOnce(t *testing.T, h http.Handler, method, path, key string, body any) (int, []byte) {
	t.Helper()
	data, err := json.Marshal(body)
	if err != nil {
		t.Fatal(err)
	}
	r := httptest.NewRequest(method, path, bytes.NewReader(data))
	r.Header.Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
	r.Header.Set(api.HeaderClientID, "gc-host")
	r.Header.Set(api.HeaderIdempotencyKey, key)
	w := httptest.NewRecorder()
	h.ServeHTTP(w, r)
	return w.Code, w.Body.Bytes()
}

func TestPendingStartOrderReceiptsWaitForPreparedTransaction(t *testing.T) {
	for _, cancel := range []bool{true, false} {
		name := "create-offline"
		if cancel {
			name = "cancel-applied"
		}
		t.Run(name, func(t *testing.T) {
			old := startOrderSweepInterval
			startOrderSweepInterval = time.Hour
			defer func() { startOrderSweepInterval = old }()
			f := newGCFixture(t)
			c, _ := client.New(f.http.URL, "gc-host")
			c.Retries = 0
			info, err := c.Register(t.Context(), "demo", "https://example.com/demo.git")
			if err != nil {
				t.Fatal(err)
			}
			p := c.Project(info.ID)
			task := gcTodoTask(t, p, "retry", "")
			_, err = c.Heartbeat(t.Context(), api.HostHeartbeat{ClientID: "gc-host", Name: "host", WorkerID: "worker", Version: "test", Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: []api.HostProject{{Project: "demo"}}}, 0)
			if err != nil {
				t.Fatal(err)
			}
			proj, _ := f.s.project(info.ID)
			req := api.NewStartOrder{TaskID: task.TaskID, Host: "host"}
			base := "/api/v1/projects/" + info.ID + "/start-orders"
			path, operation := base, "start-order"
			var body any = req
			var orderBefore *string
			var order api.StartOrder
			if cancel {
				order, err = p.CreateStartOrder(t.Context(), "initial-order", req)
				if err != nil {
					t.Fatal(err)
				}
				b, err := os.ReadFile(filepath.Join(proj.root, servicePath(startOrderName(order.ID))))
				if err != nil {
					t.Fatal(err)
				}
				text := string(b)
				orderBefore = &text
				path += "/" + order.ID + "/cancel"
				operation = "start-order-cancel:" + order.ID
				body = nil
			}
			const key = "interrupted-order"
			status, answer := requestOnce(t, f.s.Handler(), http.MethodPost, path, key, body)
			expected := http.StatusCreated
			if cancel {
				expected = http.StatusOK
			}
			if status != expected {
				t.Fatalf("first request: %d %s", status, answer)
			}
			if err := json.Unmarshal(answer, &order); err != nil {
				t.Fatal(err)
			}
			receiptRel := (receiptScope{key: key}).receipt(operation).rel()
			receiptPath := filepath.Join(proj.root, receiptRel)
			after, err := os.ReadFile(receiptPath)
			if err != nil {
				t.Fatal(err)
			}
			var pending receipt
			if err := json.Unmarshal(after, &pending); err != nil {
				t.Fatal(err)
			}
			pending.Status, pending.HTTP, pending.Body = receiptPending, 0, nil
			pending.CreatedAt = pending.CreatedAt.Add(-time.Second)
			if err := writeJSON(proj.root, receiptRel, pending); err != nil {
				t.Fatal(err)
			}
			before, err := os.ReadFile(receiptPath)
			if err != nil {
				t.Fatal(err)
			}
			orderPath := filepath.Join(proj.root, servicePath(startOrderName(order.ID)))
			orderAfter, err := os.ReadFile(orderPath)
			if err != nil {
				t.Fatal(err)
			}
			orderRel, _ := filepath.Rel(proj.board, orderPath)
			receiptBoardRel, _ := filepath.Rel(proj.board, receiptPath)
			beforeText := string(before)
			writePrepared(t, proj.board, board.FileChange{Path: orderRel, Before: orderBefore, After: string(orderAfter)}, board.FileChange{Path: receiptBoardRel, Before: &beforeText, After: string(after)})
			if !cancel {
				f.clock.advance(api.HostOnlineWindow + time.Second)
			}
			retryStatus, retryBody := requestOnce(t, f.s.Handler(), http.MethodPost, path, key, body)
			var envelope api.Error
			_ = json.Unmarshal(retryBody, &envelope)
			if retryStatus != 503 || envelope.Code != api.CodeNotReady || envelope.BoardCode != "board.transaction_pending" {
				t.Errorf("retry = %d %s; want 503 not_ready with board.transaction_pending", retryStatus, retryBody)
			}
			f.http.Close()
			if err := f.s.Close(); err != nil {
				t.Fatal(err)
			}
			kept, err := os.ReadFile(receiptPath)
			if err != nil {
				t.Fatal(err)
			}
			if !bytes.Equal(kept, before) && !bytes.Equal(kept, after) {
				t.Errorf("retry replaced staged receipt with unexpected bytes: %s", kept)
			}
			reopened, err := Open(Options{DataDir: f.s.data, Now: f.clock.now, Logger: f.s.log})
			if err != nil {
				t.Fatalf("restart cannot recover: %v", err)
			}
			defer reopened.Close()
			kept, err = os.ReadFile(receiptPath)
			if err != nil || !bytes.Equal(kept, after) {
				t.Fatalf("recovered receipt differs: %s %v", kept, err)
			}
			if err := board.RequireNoPendingFor(proj.board, serviceGroup); err != nil {
				t.Fatal(err)
			}
			gotStatus, gotBody := requestOnce(t, reopened.Handler(), http.MethodPost, path, key, body)
			if gotStatus != status || !bytes.Equal(gotBody, answer) {
				t.Fatalf("replay = %d %s; want %d %s", gotStatus, gotBody, status, answer)
			}
		})
	}
}

// Legacy pending receipts must gate applied, check, and run just like scoped ones.
func TestLegacyPendingReceiptWaitsBeforeCallbacks(t *testing.T) {
	f := newGCFixture(t)
	f.project("demo")
	info, _ := f.s.projectByName("demo")
	p, _ := f.s.project(info.ID)
	scope := receiptScope{key: "legacy-pending"}
	operation := "new"
	pending := receipt{Key: scope.key, Operation: operation, Digest: requestDigest(operation, nil), Status: receiptPending}
	if err := writeJSON(p.root, legacyReceipt(scope.key).rel(), pending); err != nil {
		t.Fatal(err)
	}
	rel, _ := filepath.Rel(p.board, filepath.Join(p.root, legacyReceipt(scope.key).rel()))
	data, err := os.ReadFile(filepath.Join(p.board, rel))
	if err != nil {
		t.Fatal(err)
	}
	before := string(data)
	writePrepared(t, p.board, board.FileChange{Path: rel, Before: &before, After: before + " "})
	snapshot := dataFiles(t, p.root)
	called := false
	p.mu.Lock()
	out := p.idempotentChecked(scope, operation, nil, func() error { called = true; return nil }, func() outcome { called = true; return outcome{} }, func() (outcome, bool) { called = true; return outcome{}, false })
	p.mu.Unlock()
	var e *board.Error
	if !errors.As(out.err, &e) || e.Code != "board.transaction_pending" || called {
		t.Fatalf("pending legacy receipt = %v, callbacks = %v", out.err, called)
	}
	if got := dataFiles(t, p.root); !maps.Equal(snapshot, got) {
		t.Fatal("pending retry wrote files")
	}
}

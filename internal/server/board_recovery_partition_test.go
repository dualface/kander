package server

import (
	"os"
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func TestBoardRecoveryPartitionsCommittedStartOrder(t *testing.T) {
	previousInterval := startOrderSweepInterval
	startOrderSweepInterval = time.Hour
	t.Cleanup(func() { startOrderSweepInterval = previousInterval })
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, p, task := recoveryProject(t, s, h)
	caller, err := client.New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := caller.Register(t.Context(), "demo", "https://example.invalid/test/repo.git"); err != nil {
		t.Fatal(err)
	}
	const hostID = "c-00000000000b-hostb"
	host, err := client.New(h.URL, hostID)
	if err != nil {
		t.Fatal(err)
	}
	hb := api.HostHeartbeat{
		ClientID: hostID, Name: "hostb", WorkerID: "worker-b", Version: "test",
		Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: []api.HostProject{{Project: "demo"}},
	}
	// The heartbeat populates the open-order cache before the disk write.
	if first, err := host.Heartbeat(t.Context(), hb, 0); err != nil || len(first.Orders) != 0 {
		t.Fatalf("initial heartbeat: %+v %v", first, err)
	}
	wake := s.hosts.changed()
	cursor := recoveryEvents(t, p, "", true)
	blocked := true // The retry gate synchronizes this flag with the hook.
	s.indexFault = func(_ *project, phase string) error {
		if phase == "recover" && blocked {
			return errInterruptedPublication
		}
		return nil
	}
	gate := holdRecoveryRetries(s)
	failPublicationOnce(s, "journal-committed-phase")
	req := api.NewStartOrder{TaskID: task, Host: hb.Name}
	order, err := p.CreateStartOrder(t.Context(), "interrupted-order", req)
	if err != nil {
		t.Fatalf("committed start order must replay its staged receipt: %v", err)
	}
	gate.expectAttempt(t, 1)

	pending, err := board.PendingOperationIDs(proj.board)
	if err != nil || len(pending.Prepared) != 0 || len(pending.Unpartitioned) != 1 {
		t.Fatalf("want only one committed operation awaiting partition: %+v %v", pending, err)
	}
	base := filepath.Join(proj.board, ".kander", "operations")
	record := pending.Unpartitioned[0] + ".json"
	if _, err := os.Stat(filepath.Join(base, "pending", record)); err != nil {
		t.Fatalf("pending journal file: %v", err)
	}
	if stale, err := host.Heartbeat(t.Context(), hb, 0); err != nil || len(stale.Orders) != 0 {
		t.Fatalf("heartbeat before recovery: %+v %v", stale, err)
	}
	requireHostChange(t, wake, false)

	blocked = false
	gate.next(t)
	waitForRecoveryList(t, p)
	pending, err = board.PendingOperationIDs(proj.board)
	if err != nil || len(pending.Prepared)+len(pending.Unpartitioned) != 0 {
		t.Fatalf("journal after recovery: %+v %v", pending, err)
	}
	if _, err := os.Stat(filepath.Join(base, "committed", record)); err != nil {
		t.Fatalf("operation was not moved to committed: %v", err)
	}
	requireHostChange(t, wake, true)
	page, err := p.Events(t.Context(), cursor, 0)
	if err != nil || page.Reset || len(page.Events) != 1 || page.Events[0].Type != api.EventTypeStartOrderCreated || page.Events[0].OrderID != order.ID {
		t.Fatalf("recovered start order events on cursor %q = %+v, %v", cursor, page, err)
	}
	if visible, err := host.Heartbeat(t.Context(), hb, 0); err != nil || len(visible.Orders) != 1 || visible.Orders[0].ID != order.ID {
		t.Fatalf("heartbeat does not expose the recovered order: %+v %v", visible, err)
	}
	if _, err := p.CreateStartOrder(t.Context(), "different-key", req); !api.IsCode(err, api.CodeStartOrderOpen) {
		t.Fatalf("recovered order did not fence a duplicate: %v", err)
	}
}

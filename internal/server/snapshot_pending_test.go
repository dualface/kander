package server

import (
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
)

// A group snapshot, the read a subscription with a watched group makes, is
// refused with transaction_pending while in-process recovery of a prepared
// record is blocked, and answers again once recovery finished. Subscribers
// classify that refusal as recoverable and retry it.
func TestSnapshotRefusedWhileRecoveryIsBlocked(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, p, id := recoveryProject(t, s, h)
	task, holder := recoveryClaim(t, p, id)
	var blocked atomic.Bool
	blocked.Store(true)
	s.indexFault = func(_ *project, phase string) error {
		if phase == "recover" && blocked.Load() {
			return errInterruptedPublication
		}
		return nil
	}
	s.indexRetryDelay = func(int) time.Duration { return 5 * time.Millisecond }
	failPublicationOnce(s, "files")
	doc := api.Document{Path: "spec.md", Text: task.Text + "\nRecovery test.\n", ExpectedRevision: task.Revision}
	if _, err := p.PutDocument(t.Context(), "interrupted-put", id, doc, &holder); err != nil {
		t.Fatalf("put at files must replay its staged response: %v", err)
	}
	op := onlyPreparedID(t, proj)
	query := api.SnapshotQuery{Groups: []string{"20261204-pending-snapshot-group"}}
	_, err := p.Snapshot(t.Context(), query)
	requirePending(t, err, op)

	blocked.Store(false)
	waitForRecoveryList(t, p)
	if _, err := p.Snapshot(t.Context(), query); err != nil {
		t.Fatalf("snapshot after recovery: %v", err)
	}
}

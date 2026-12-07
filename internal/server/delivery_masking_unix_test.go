//go:build unix

package server_test

import (
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"golang.org/x/sys/unix"
)

// A FIFO placed at delivered/<task>.json must fail closed within a tight bound
// rather than blocking the request while holding the project lock.
func TestDeliveredIndexFIFOFailsClosedWithoutBlocking(t *testing.T) {
	f := newFixture(t)
	a := f.project("host-a")
	card := todoTask(t, a, "delivered-fifo")
	g1, err := claim(t, a, card.TaskID, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	commitA := strings.Repeat("a", 40)
	publishEvidence(t, a, g1, commitA, "baseline", "g1-base")
	prepareCompletableCard(t, a, g1)
	closeNoDeliveryPlan(t, a, g1, commitA)

	deliveredDir := filepath.Join(serviceGroupDir(t, f, a.ID()), "delivered")
	if err := os.MkdirAll(deliveredDir, 0o700); err != nil {
		t.Fatal(err)
	}
	fifo := filepath.Join(deliveredDir, card.TaskID+".json")
	if err := unix.Mkfifo(fifo, 0o600); err != nil {
		t.Skip(err)
	}

	runBounded := func(label string, fn func() error) {
		t.Helper()
		done := make(chan error, 1)
		go func() { done <- fn() }()
		select {
		case err := <-done:
			if err == nil {
				t.Fatalf("%s must fail closed when delivered index is a FIFO", label)
			}
		case <-time.After(5 * time.Second):
			t.Fatalf("%s blocked past the bound on a FIFO delivered index", label)
		}
	}

	ctx := t.Context()
	runBounded("taskIntegration", func() error {
		view, err := a.TaskIntegration(ctx, card.TaskID)
		if err == nil && view.Phase == "not-applicable" {
			return nil
		}
		return err
	})
	runBounded("completionIntegration", func() error {
		_, err := f.srv.CompletionEvidence(a.ID(), card.TaskID, g1.Claim.Generation)
		return err
	})
	proof := &client.Claim{Token: g1.Token, Generation: g1.Claim.Generation}
	runBounded("move done", func() error {
		_, err := a.Move(ctx, "fifo-done", card.TaskID, api.Move{State: "done", Result: "completed"}, proof)
		return err
	})
}

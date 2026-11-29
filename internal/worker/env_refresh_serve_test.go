package worker

import (
	"context"
	"errors"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/remote"
)

// The resolution modes of a serving worker in these tests.
const (
	resolveSucceeds int32 = iota
	resolveChanges
	resolveBlocks
)

// refreshServe runs Serve with a resolver whose mode the test switches and a counted
// worker.json writer.
type refreshServe struct {
	*rig
	mode     atomic.Int32
	entered  atomic.Int32
	canceled atomic.Int32
	// heldAtCancel records whether worker.lock was still held when a blocked resolution was
	// canceled.
	heldAtCancel atomic.Bool
	writes       atomic.Int32
	scans        atomic.Int32
	opts         Options
}

func newRefreshServe(t *testing.T) *refreshServe {
	s := &refreshServe{rig: newRig(t)}
	first, second := filepath.Join(t.TempDir(), "first"), filepath.Join(t.TempDir(), "second")
	s.opts = s.options()
	s.opts.EnvPoll = 2 * time.Millisecond
	s.opts.ResolveEnvironment = func(ctx context.Context, _ []string) (Resolution, error) {
		switch s.mode.Load() {
		case resolveChanges:
			return Resolution{Env: []string{"PATH=" + second, "WORKER_SERVE_PROBE=secret-5d1e"}, Source: envSourceLoginShell}, nil
		case resolveBlocks:
			s.entered.Add(1)
			<-ctx.Done()
			held, _ := remote.WorkerHeld(s.home)
			s.heldAtCancel.Store(held)
			s.canceled.Add(1)
			return Resolution{}, ctx.Err()
		}
		return Resolution{Env: []string{"PATH=" + first}, Source: envSourceLoginShell}, nil
	}
	s.opts.WriteRecord = func(home string, r remote.WorkerRecord) error {
		s.writes.Add(1)
		return remote.WriteWorkerRecord(home, r)
	}
	return s
}

func (s *refreshServe) serve(ctx context.Context) <-chan error {
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, s.opts) }()
	waitFor(s.t, "the first resolution", func() bool {
		record, _, _ := remote.ReadWorkerRecord(s.home)
		return !record.EnvAttemptedAt.IsZero()
	})
	return done
}

// rescan writes a new scan time into host.json, which makes the supervisor resolve again.
func (s *refreshServe) rescan() {
	writeScan(s.t, s.home, remote.HostScan{ScannedAt: s.now().Add(time.Duration(s.scans.Add(1)) * time.Second)})
}

// A blocked refresh holds up neither the renewals nor the work rounds; a successful one rewrites
// only the environment fields of worker.json, without any value.
func TestRefreshHoldsUpNoLoop(t *testing.T) {
	s := newRefreshServe(t)
	s.claimed("refresh-loops")
	ctx, cancel := context.WithCancel(t.Context())
	done := s.serve(ctx)
	before := readRecord(t, s.home)
	s.mode.Store(resolveChanges)
	s.advance(time.Second)
	s.rescan()
	waitFor(t, "the refreshed record", func() bool { return readRecord(t, s.home).EnvAttemptedAt.After(before.EnvAttemptedAt) })
	after := readRecord(t, s.home)
	if after.Version != before.Version || after.PID != before.PID || after.Executable != before.Executable ||
		after.Handover != before.Handover || after.Managed != before.Managed || !after.StartedAt.Equal(before.StartedAt) {
		t.Fatalf("a refresh changed other fields: %+v -> %+v", before, after)
	}
	if strings.Contains(recordBytes(t, s.home), "secret-5d1e") || strings.Contains(s.sink.text(), "secret-5d1e") {
		t.Fatal("a variable value reached worker.json or the log")
	}
	s.mode.Store(resolveBlocks)
	s.rescan()
	waitFor(t, "the blocked resolution", func() bool { return s.entered.Load() == 1 })
	s.expectRenewal()
	s.ticks(3)
	finish(t, done, cancel)
	if s.canceled.Load() != 1 {
		t.Fatal("Serve returned before the blocked resolution was canceled")
	}
}

// A handover pauses the supervisor before it releases worker.lock: the resolution in progress
// is canceled while the lock is held, and nothing writes worker.json afterwards.
func TestHandoverPausesTheRefresh(t *testing.T) {
	s := newRefreshServe(t)
	s.opts.ExitOnHandover = true
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	done := s.serve(ctx)
	s.mode.Store(resolveBlocks)
	s.rescan()
	waitFor(t, "the blocked resolution", func() bool { return s.entered.Load() == 1 })
	s.writeExecutable("v2")
	select {
	case err := <-done:
		if err != nil {
			t.Fatal(err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not exit for the handover")
	}
	if s.canceled.Load() != 1 || !s.heldAtCancel.Load() {
		t.Fatalf("canceled %d, lock held at the cancel %v", s.canceled.Load(), s.heldAtCancel.Load())
	}
	writes := s.writes.Load()
	s.rescan()
	time.Sleep(50 * time.Millisecond)
	if s.writes.Load() != writes || s.entered.Load() != 1 {
		t.Fatal("the worker refreshed after its handover")
	}
}

// A failed handover takes the lock back and resumes the supervisor.
func TestFailedHandoverResumesTheRefresh(t *testing.T) {
	s := newRefreshServe(t)
	s.spawn = func(string, string) (Successor, error) { return nil, errors.New("exec format error") }
	ctx, cancel := context.WithCancel(t.Context())
	done := s.serve(ctx)
	s.mode.Store(resolveBlocks)
	s.rescan()
	waitFor(t, "the blocked resolution", func() bool { return s.entered.Load() == 1 })
	s.writeExecutable("v2")
	waitFor(t, "the start attempt", func() bool { return s.spawns.Load() == 1 })
	waitFor(t, "the lock back", func() bool { held, _ := remote.WorkerHeld(s.home); return held })
	if s.canceled.Load() != 1 {
		t.Fatal("the handover did not cancel the resolution")
	}
	s.rescan()
	waitFor(t, "a resolution after the failed handover", func() bool { return s.entered.Load() == 2 })
	finish(t, done, cancel)
}

// Serve returns after the supervisor and the watcher ended, and nothing writes worker.json
// after it returned.
func TestServeEndsTheRefreshBeforeItReturns(t *testing.T) {
	s := newRefreshServe(t)
	var watching atomic.Bool
	s.opts.WatchEnvironment = func(ctx context.Context, _ func()) error {
		watching.Store(true)
		<-ctx.Done()
		time.Sleep(20 * time.Millisecond)
		watching.Store(false)
		return nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	done := s.serve(ctx)
	waitFor(t, "the watcher", watching.Load)
	s.mode.Store(resolveBlocks)
	s.rescan()
	waitFor(t, "the blocked resolution", func() bool { return s.entered.Load() == 1 })
	finish(t, done, cancel)
	if watching.Load() || s.canceled.Load() != 1 {
		t.Fatalf("after Serve: watching %v, canceled %d", watching.Load(), s.canceled.Load())
	}
	writes := s.writes.Load()
	time.Sleep(50 * time.Millisecond)
	if s.writes.Load() != writes {
		t.Fatal("worker.json was written after Serve returned")
	}
}

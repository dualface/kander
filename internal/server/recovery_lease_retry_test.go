package server

import (
	"path/filepath"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// TestBoardRecoveryRebuildPreservesLeaseRefreshAcrossRetry verifies PMQA-006:
// when in-process recovery settles claims (clearing recoverySettle) and the
// first rebuild attempt's boundaryRefreshStartupLeases exceeds the TTL reserve,
// the first attempt fails closed WITHOUT finishing rebuild and retains
// recoveryLeasePending=true across retries; the second attempt re-runs the
// boundary refresh before FinishIndexRebuild, leaving the active claim live
// and refusing competing takeover with CodeLeaseActive.
func TestBoardRecoveryRebuildPreservesLeaseRefreshAcrossRetry(t *testing.T) {
	s, h, clock := openRecoveryTest(t, quietIndexLogger())
	proj, p, taskID := recoveryProject(t, s, h)
	task, _ := recoveryClaim(t, p, taskID)

	// Stage a prepared board operation and advance the clock past TTL so the
	// claimed task requires recovery settlement + boundary lease refresh.
	rel := filepath.Join(".kander", "groups", serviceGroup, "retry-lease.txt")
	writePrepared(t, proj.board, board.FileChange{Path: rel, After: "replayed"})
	clock.seconds.Add(int64(2 * api.DefaultTTL / time.Second))

	origRefresh := boundaryRefreshStartupLeases
	t.Cleanup(func() { boundaryRefreshStartupLeases = origRefresh })
	refreshAttempts := 0
	boundaryRefreshStartupLeases = func(pr *project) error {
		refreshAttempts++
		err := origRefresh(pr)
		if refreshAttempts == 1 {
			// Attempt 1's index refresh consumes 2*TTL after startupLeases set the floor.
			clock.seconds.Add(int64(2 * api.DefaultTTL / time.Second))
		}
		return err
	}

	proj.mu.Lock()
	proj.indexRebuilding.Store(true)
	proj.indexWake = make(chan struct{}, 1)
	proj.mu.Unlock()

	// Attempt 1: replays prepared op, settles claims (recoverySettle -> false,
	// recoveryLeasePending -> true), runs boundaryRefreshStartupLeases which
	// overruns TTL -> MUST fail closed and keep indexRebuilding=true + recoveryLeasePending=true.
	rebuilt, err := proj.tryIndexRebuild()
	if err == nil || rebuilt {
		t.Fatalf("attempt 1 overrunning TTL must fail closed: rebuilt=%v err=%v", rebuilt, err)
	}
	if refreshAttempts != 1 {
		t.Fatalf("attempt 1 refreshAttempts = %d, want 1", refreshAttempts)
	}
	proj.mu.Lock()
	if proj.recoverySettle {
		proj.mu.Unlock()
		t.Fatal("attempt 1 should have cleared recoverySettle after SettleClaims")
	}
	if !proj.recoveryLeasePending {
		proj.mu.Unlock()
		t.Fatal("attempt 1 must retain recoveryLeasePending=true across retry after TTL overrun")
	}
	if !proj.indexRebuilding.Load() || proj.indexWake == nil {
		proj.mu.Unlock()
		t.Fatalf("attempt 1 must remain rebuilding with active worker: rebuilding=%v wake=%v",
			proj.indexRebuilding.Load(), proj.indexWake != nil)
	}
	proj.mu.Unlock()

	// Attempt 2: recoverySettle is now false, but recoveryLeasePending is STILL true ->
	// MUST re-run boundaryRefreshStartupLeases before FinishIndexRebuild, clear
	// recoveryLeasePending=false, and expose the claim as ClaimActive!
	rebuilt, err = proj.tryIndexRebuild()
	if err != nil || !rebuilt {
		t.Fatalf("attempt 2 must succeed after healthy boundary refresh: rebuilt=%v err=%v", rebuilt, err)
	}
	if refreshAttempts != 2 {
		t.Fatalf("attempt 2 refreshAttempts = %d, want 2 (retry must not skip refresh)", refreshAttempts)
	}
	proj.mu.Lock()
	if proj.recoveryLeasePending || proj.indexRebuilding.Load() || proj.indexWake != nil {
		proj.mu.Unlock()
		t.Fatalf("attempt 2 post-state dirty: pending=%v rebuilding=%v wake=%v",
			proj.recoveryLeasePending, proj.indexRebuilding.Load(), proj.indexWake != nil)
	}
	proj.mu.Unlock()

	shown, err := p.Show(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	if shown.Claim == nil || shown.Claim.Status != api.ClaimActive {
		t.Fatalf("Show after attempt 2 recovery: claim=%+v, want ClaimActive", shown.Claim)
	}
	other, err := client.New(h.URL, "host-b")
	if err != nil {
		t.Fatal(err)
	}
	_, err = other.Project(proj.info.ID).Takeover(t.Context(), "", taskID, api.ClaimRequest{
		BranchMode:         "main-develop",
		ClientID:           "host-b",
		ExecutionID:        "competing-exec",
		Owner:              "codex",
		Decision:           "user:takeover",
		ExpectedGeneration: task.Claim.Generation,
	})
	if !api.IsCode(err, api.CodeLeaseActive) {
		t.Fatalf("competing takeover after attempt 2 recovery: got %v, want CodeLeaseActive", err)
	}
}

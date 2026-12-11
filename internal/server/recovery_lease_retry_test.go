package server

import (
	"bytes"
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// TestBoardRecoveryRebuildPreservesLeaseRefreshAcrossRetry verifies PMQA-006:
// when in-process recovery settles claims (clearing recoverySettle) and the
// first rebuild attempt's boundaryRefreshStartupLeases exceeds the TTL reserve:
//  1. Attempt 1 fails closed WITHOUT finishing rebuild and retains
//     recoveryLeasePending=true across retries.
//  2. During the backoff interval between Attempt 1 and Attempt 2, competing
//     file-side Takeover requests are refused with CodeNotReady instead of
//     observing the unrefreshed claim file as lapsed.
//  3. Attempt 2 re-runs the boundary refresh, steps ConfirmRecoveryLeases before
//     FinishIndexRebuild, leaves the active claim live, and refuses competing
//     takeover with CodeLeaseActive.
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

	// During the backoff interval between Attempt 1 and Attempt 2, a competing
	// Takeover hits file-side lockBoard directly and MUST be refused with
	// CodeNotReady rather than stealing the unrefreshed active lease.
	other, err := client.New(h.URL, "host-b")
	if err != nil {
		t.Fatal(err)
	}
	other.Retries = 0
	_, err = other.Project(proj.info.ID).Takeover(t.Context(), "", taskID, api.ClaimRequest{
		BranchMode:         "main-develop",
		ClientID:           "host-b",
		ExecutionID:        "competing-backoff",
		Owner:              "codex",
		Decision:           "user:takeover-during-backoff",
		ExpectedGeneration: task.Claim.Generation,
		ExpectedRevision:   task.Revision,
	})
	if !api.IsCode(err, api.CodeNotReady) {
		t.Fatalf("competing takeover during recovery backoff: got %v, want CodeNotReady", err)
	}

	// Attempt 2: recoverySettle is now false, but recoveryLeasePending is STILL true ->
	// MUST re-run boundaryRefreshStartupLeases and ConfirmRecoveryLeases before
	// FinishIndexRebuild, clear recoveryLeasePending=false, and expose ClaimActive.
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
	_, err = other.Project(proj.info.ID).Takeover(t.Context(), "", taskID, api.ClaimRequest{
		BranchMode:         "main-develop",
		ClientID:           "host-b",
		ExecutionID:        "competing-exec",
		Owner:              "codex",
		Decision:           "user:takeover",
		ExpectedGeneration: task.Claim.Generation,
		ExpectedRevision:   shown.Revision,
	})
	if !api.IsCode(err, api.CodeLeaseActive) {
		t.Fatalf("competing takeover after attempt 2 recovery: got %v, want CodeLeaseActive", err)
	}
}

// TestBoardRecoveryReadyCompatPathAndBackoffTakeover reproduces the exact
// PMQA-006 ready-compatibility sequence:
//  1. Attempt 1 replays Prepared (setting recoverySettle=true), then hits a
//     transient reconcileClaims I/O error before SettleClaims runs.
//  2. During backoff, a full import completes and unlockBoard steps
//     FullImportReconciled, transitioning indexRebuilding -> false (phase=ready)
//     while preserving recoverySettle=true and indexWake != nil.
//  3. Competing Takeover during backoff (phase=ready, recoverySettle=true) is
//     refused with CodeNotReady.
//  4. Attempt 2 settles claims (recoverySettle -> false, recoveryLeasePending -> true),
//     then its boundaryRefreshStartupLeases overruns TTL and fails closed while
//     phase remains ready.
//  5. Competing Takeover during backoff (phase=ready, recoverySettle=false,
//     recoveryLeasePending=true) is STILL refused with CodeNotReady.
//  6. Attempt 3 MUST NOT early-exit via WorkerExit despite phase=ready and
//     recoverySettle=false; it re-runs boundaryRefreshStartupLeases, steps
//     ConfirmRecoveryLeases + FinishIndexRebuild, exposes ClaimActive, and
//     refuses competing Takeover with CodeLeaseActive.
func TestBoardRecoveryReadyCompatPathAndBackoffTakeover(t *testing.T) {
	s, h, clock := openRecoveryTest(t, quietIndexLogger())
	proj, p, taskID := recoveryProject(t, s, h)
	task, _ := recoveryClaim(t, p, taskID)

	// Create a second unclaimed card so injecting a transient corrupt claim
	// file for it fails reconcileClaims cleanly on Attempt 1 without touching
	// the claimed card's record or relying on POSIX chmod permissions.
	second, err := p.NewTask(t.Context(), "", api.NewTask{
		Type: "feature", Slug: "second-card", Title: "Second card for transient fault", Language: "en",
	})
	if err != nil {
		t.Fatal(err)
	}
	corruptClaim := filepath.Join(proj.root, claimPath(second.TaskID))
	if err := os.WriteFile(corruptClaim, []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}

	rel := filepath.Join(".kander", "groups", serviceGroup, "ready-compat.txt")
	writePrepared(t, proj.board, board.FileChange{Path: rel, After: "replayed"})
	clock.seconds.Add(int64(2 * api.DefaultTTL / time.Second))

	proj.mu.Lock()
	proj.indexRebuilding.Store(true)
	proj.indexWake = make(chan struct{}, 1)
	proj.mu.Unlock()

	// Attempt 1: replays Prepared (recoverySettle=true), fails in reconcileClaims.
	if rebuilt, err := proj.tryIndexRebuild(); err == nil || rebuilt {
		t.Fatalf("attempt 1 must fail transiently in reconcileClaims: rebuilt=%v err=%v", rebuilt, err)
	}
	proj.mu.Lock()
	if !proj.recoverySettle || proj.recoveryLeasePending || !proj.indexRebuilding.Load() {
		proj.mu.Unlock()
		t.Fatalf("unexpected state after attempt 1: settle=%v pending=%v rebuilding=%v",
			proj.recoverySettle, proj.recoveryLeasePending, proj.indexRebuilding.Load())
	}
	proj.mu.Unlock()

	// Remove the transient corrupt claim file and simulate a full import
	// reconciliation through unlockBoard (FullImportReconciled -> phase=ready).
	if err := os.Remove(corruptClaim); err != nil {
		t.Fatal(err)
	}
	proj.mu.Lock()
	proj.indexFull = true
	proj.unlockBoard()

	proj.mu.Lock()
	if proj.indexRebuilding.Load() || !proj.recoverySettle || proj.recoveryLeasePending || proj.indexWake == nil {
		proj.mu.Unlock()
		t.Fatalf("expected ready+recoverySettle after FullImportReconciled: rebuilding=%v settle=%v pending=%v wake=%v",
			proj.indexRebuilding.Load(), proj.recoverySettle, proj.recoveryLeasePending, proj.indexWake != nil)
	}
	proj.mu.Unlock()

	other, err := client.New(h.URL, "host-b")
	if err != nil {
		t.Fatal(err)
	}
	other.Retries = 0
	attemptTakeover := func(execID string) error {
		_, err := other.Project(proj.info.ID).Takeover(t.Context(), "", taskID, api.ClaimRequest{
			BranchMode:         "main-develop",
			ClientID:           "host-b",
			ExecutionID:        execID,
			Owner:              "codex",
			Decision:           "user:takeover",
			ExpectedGeneration: task.Claim.Generation,
			ExpectedRevision:   task.Revision,
		})
		return err
	}

	// Competing Takeover while phase=ready && recoverySettle=true MUST fail closed.
	if err := attemptTakeover("competing-ready-settle"); !api.IsCode(err, api.CodeNotReady) {
		t.Fatalf("takeover during ready+recoverySettle: got %v, want CodeNotReady", err)
	}

	origRefresh := boundaryRefreshStartupLeases
	t.Cleanup(func() { boundaryRefreshStartupLeases = origRefresh })
	refreshCalls := 0
	boundaryRefreshStartupLeases = func(pr *project) error {
		refreshCalls++
		err := origRefresh(pr)
		if refreshCalls == 1 {
			clock.seconds.Add(int64(2 * api.DefaultTTL / time.Second))
		}
		return err
	}

	// Attempt 2: settles claims (recoverySettle->false, recoveryLeasePending->true),
	// then boundary refresh overruns TTL -> fails closed while phase stays ready.
	if rebuilt, err := proj.tryIndexRebuild(); err == nil || rebuilt {
		t.Fatalf("attempt 2 overrunning TTL must fail closed: rebuilt=%v err=%v", rebuilt, err)
	}
	proj.mu.Lock()
	if proj.indexRebuilding.Load() || proj.recoverySettle || !proj.recoveryLeasePending || proj.indexWake == nil {
		proj.mu.Unlock()
		t.Fatalf("expected ready+recoveryLeasePending after attempt 2: rebuilding=%v settle=%v pending=%v wake=%v",
			proj.indexRebuilding.Load(), proj.recoverySettle, proj.recoveryLeasePending, proj.indexWake != nil)
	}
	proj.mu.Unlock()

	// Competing Takeover while phase=ready && !recoverySettle && recoveryLeasePending=true MUST fail closed.
	if err := attemptTakeover("competing-ready-pending"); !api.IsCode(err, api.CodeNotReady) {
		t.Fatalf("takeover during ready+recoveryLeasePending: got %v, want CodeNotReady", err)
	}

	// Attempt 3: MUST NOT early-exit via WorkerExit despite phase=ready and
	// recoverySettle=false; must refresh leases, confirm, and clear indexWake.
	rebuilt, err := proj.tryIndexRebuild()
	if err != nil || !rebuilt {
		t.Fatalf("attempt 3 must complete ready-compat lease refresh: rebuilt=%v err=%v", rebuilt, err)
	}
	if refreshCalls != 2 {
		t.Fatalf("attempt 3 refreshCalls = %d, want 2 (WorkerExit must not abandon recoveryLeasePending)", refreshCalls)
	}
	proj.mu.Lock()
	if proj.recoveryLeasePending || proj.recoverySettle || proj.indexRebuilding.Load() || proj.indexWake != nil {
		proj.mu.Unlock()
		t.Fatalf("attempt 3 post-state dirty: pending=%v settle=%v rebuilding=%v wake=%v",
			proj.recoveryLeasePending, proj.recoverySettle, proj.indexRebuilding.Load(), proj.indexWake != nil)
	}
	proj.mu.Unlock()

	shown, err := p.Show(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	if shown.Claim == nil || shown.Claim.Status != api.ClaimActive {
		t.Fatalf("Show after attempt 3: claim=%+v, want ClaimActive", shown.Claim)
	}
	if err := attemptTakeover("competing-after-attempt3"); !api.IsCode(err, api.CodeLeaseActive) {
		t.Fatalf("takeover after attempt 3: got %v, want CodeLeaseActive", err)
	}
}

func setupTwoProjectClaimFixture(t *testing.T) (dataDir, alphaID, betaID, taskID string, gen, rev uint64, baseTime time.Time) {
	t.Helper()
	baseTime = time.Date(2026, 12, 11, 10, 0, 0, 0, time.UTC)
	setupNow := baseTime
	dataDir = t.TempDir()
	s, err := Open(Options{DataDir: dataDir, Now: func() time.Time { return setupNow }, Logger: quietIndexLogger()})
	if err != nil {
		t.Fatal(err)
	}
	h := httptest.NewServer(s.Handler())
	c, err := client.New(h.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	alpha, err := c.Register(t.Context(), "alpha", "https://example.invalid/test/alpha.git")
	if err != nil {
		t.Fatal(err)
	}
	setupNow = baseTime.Add(time.Second)
	beta, err := c.Register(t.Context(), "beta", "https://example.invalid/test/beta.git")
	if err != nil {
		t.Fatal(err)
	}
	setupNow = baseTime
	p := c.Project(alpha.ID)
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "embed-barrier", Title: "Embedded barrier test", Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	ready := string(bytes.ReplaceAll([]byte(task.Text), []byte("<FILL_IN>"), []byte("filled")))
	ready = string(bytes.Replace([]byte(ready), []byte("- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n"), []byte("- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n"), 1))
	ready = string(bytes.Replace([]byte(ready), []byte("## DISCUSSION\n"), []byte("## DISCUSSION\n\nSELF_REVIEW: PASS\n"), 1))
	if _, err := p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: ready, ExpectedRevision: task.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err := p.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
	grant, err := p.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{
		BranchMode:  "main-develop",
		ClientID:    "host-a",
		ExecutionID: "exec-alpha-1",
		Owner:       "codex",
	})
	if err != nil {
		t.Fatal(err)
	}
	shown, err := p.Show(t.Context(), task.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	h.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}
	return dataDir, alpha.ID, beta.ID, task.TaskID, grant.Claim.Generation, shown.Revision, baseTime
}

// TestEmbeddedHandlerSharedFirstRequestActivationBarrier verifies PMQA-002 for
// embedded callers: constructing one or more Handler() values does NOT run the
// serving barrier prematurely; instead, all returned handlers share s.servingOnce
// on first request admission so both delayed listening after Handler()
// construction and concurrent Handler() construction wait for the single
// completion barrier before admitting any request.
func TestEmbeddedHandlerSharedFirstRequestActivationBarrier(t *testing.T) {
	t.Run("delayed_listen_after_handler_construction", func(t *testing.T) {
		dataDir, alphaID, _, taskID, gen, rev, baseTime := setupTwoProjectClaimFixture(t)
		var curNanos atomic.Int64
		curNanos.Store(baseTime.UnixNano())
		clock := func() time.Time { return time.Unix(0, curNanos.Load()).UTC() }

		s, err := Open(Options{DataDir: dataDir, Now: clock, Logger: quietIndexLogger()})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()

		// Construct two handlers BEFORE host setup delay; neither may satisfy
		// the serving barrier early or bypass it later.
		h1 := s.Handler()
		h2 := s.Handler()

		// Advance clock by 2*DefaultTTL AFTER Open() and AFTER Handler() returned,
		// BEFORE the host starts serving requests.
		curNanos.Add(int64(2 * api.DefaultTTL))
		srv1 := httptest.NewServer(h1)
		defer srv1.Close()
		srv2 := httptest.NewServer(h2)
		defer srv2.Close()

		c1, err := client.New(srv1.URL, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		shown, err := c1.Project(alphaID).Show(t.Context(), taskID)
		if err != nil {
			t.Fatal(err)
		}
		wantMin := clock().Add(api.DefaultTTL)
		if shown.Claim == nil || shown.Claim.Status != api.ClaimActive || shown.Claim.ExpiresAt.Before(wantMin) {
			t.Fatalf("first request after post-Handler delay: claim=%+v want ClaimActive expires>=%v", shown.Claim, wantMin)
		}
		c2, err := client.New(srv2.URL, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		_, err = c2.Project(alphaID).Takeover(t.Context(), "", taskID, api.ClaimRequest{
			BranchMode:         "main-develop",
			ClientID:           "host-b",
			ExecutionID:        "competing-delayed",
			Owner:              "codex",
			Decision:           "user:takeover",
			ExpectedGeneration: gen,
			ExpectedRevision:   rev,
		})
		if !api.IsCode(err, api.CodeLeaseActive) {
			t.Fatalf("takeover on second handler after delayed activation: got %v, want CodeLeaseActive", err)
		}
	})

	t.Run("concurrent_handler_construction_waits_for_shared_barrier", func(t *testing.T) {
		dataDir, alphaID, betaID, taskID, gen, rev, baseTime := setupTwoProjectClaimFixture(t)
		var curNanos atomic.Int64
		curNanos.Store(baseTime.UnixNano())
		clock := func() time.Time { return time.Unix(0, curNanos.Load()).UTC() }

		// Record every authorized route dispatch entering s.routes().handler()
		// (which runs strictly AFTER s.activateServing()). Because the second
		// request targets beta (never touching alpha.mu), only the shared
		// s.servingOnce barrier prevents dispatch while alpha is paused.
		var dispatched atomic.Int32
		s, err := Open(Options{
			DataDir: dataDir,
			Now:     clock,
			Logger:  quietIndexLogger(),
			Hooks: Hooks{
				Authorize: func(_ context.Context, _ Request) error {
					dispatched.Add(1)
					return nil
				},
			},
		})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()

		// Construct two handlers concurrently.
		var h1, h2 http.Handler
		var wg sync.WaitGroup
		wg.Add(2)
		go func() { defer wg.Done(); h1 = s.Handler() }()
		go func() { defer wg.Done(); h2 = s.Handler() }()
		wg.Wait()

		// Wrap h2 with an arrival signal BEFORE entering h2.ServeHTTP so the
		// test synchronizes on actual request arrival before checking that
		// neither route dispatch nor beta's response bypassed s.servingOnce.
		h2Arrived := make(chan struct{})
		var h2ArriveOnce sync.Once
		h2Observed := http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			h2ArriveOnce.Do(func() { close(h2Arrived) })
			h2.ServeHTTP(w, r)
		})

		srv1 := httptest.NewServer(h1)
		defer srv1.Close()
		srv2 := httptest.NewServer(h2Observed)
		defer srv2.Close()

		// Erode leases past TTL before the first request arrives on either handler.
		curNanos.Add(int64(2 * api.DefaultTTL))

		origRefresh := boundaryRefreshStartupLeases
		t.Cleanup(func() { boundaryRefreshStartupLeases = origRefresh })
		entered := make(chan struct{})
		release := make(chan struct{})
		var releaseOnce sync.Once
		releaseBarrier := func() { releaseOnce.Do(func() { close(release) }) }
		// Registered AFTER defer srv1.Close()/srv2.Close() (LIFO), so any early
		// t.Fatalf releases the blocked first request BEFORE srv.Close() waits.
		defer releaseBarrier()
		var enteredOnce sync.Once
		boundaryRefreshStartupLeases = func(pr *project) error {
			enteredOnce.Do(func() {
				close(entered)
				<-release
			})
			return origRefresh(pr)
		}

		showErrCh := make(chan error, 1)
		var shown api.Task
		go func() {
			c1, err := client.New(srv1.URL, "host-b")
			if err != nil {
				showErrCh <- err
				return
			}
			shown, err = c1.Project(alphaID).Show(t.Context(), taskID)
			showErrCh <- err
		}()

		select {
		case <-entered:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for first request to enter shared activation barrier")
		}

		// Launch a request on h2 targeting beta (which does NOT acquire
		// alpha.mu, currently held by the paused refresh). A leaky CAS would
		// immediately dispatch beta through Authorize and return HTTP 200.
		betaErrCh := make(chan error, 1)
		go func() {
			c2, err := client.New(srv2.URL, "host-b")
			if err != nil {
				betaErrCh <- err
				return
			}
			c2.Retries = 0
			_, err = c2.Project(betaID).List(t.Context(), "")
			betaErrCh <- err
		}()

		select {
		case <-h2Arrived:
		case <-time.After(5 * time.Second):
			t.Fatal("timed out waiting for second handler request to arrive at h2.ServeHTTP")
		}

		// h2 MUST remain blocked on s.servingOnce with zero route dispatches
		// until release closes.
		select {
		case err := <-betaErrCh:
			t.Fatalf("second handler bypassed in-flight shared activation barrier on beta with err=%v", err)
		case <-time.After(150 * time.Millisecond):
		}
		if got := dispatched.Load(); got != 0 {
			t.Fatalf("route dispatched %d times before shared activation barrier completed, want 0", got)
		}

		releaseBarrier()
		if err := <-showErrCh; err != nil {
			t.Fatalf("first handler Show error: %v", err)
		}
		if shown.Claim == nil || shown.Claim.Status != api.ClaimActive {
			t.Fatalf("first handler Show claim=%+v, want ClaimActive", shown.Claim)
		}
		if err := <-betaErrCh; err != nil {
			t.Fatalf("second handler beta List after barrier release: %v", err)
		}
		if got := dispatched.Load(); got < 2 {
			t.Fatalf("dispatched = %d after both requests completed, want >= 2", got)
		}

		// Follow up on h2 with a competing Takeover against alpha to confirm
		// active lease protection holds across the second handler as well.
		c2, err := client.New(srv2.URL, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		c2.Retries = 0
		_, err = c2.Project(alphaID).Takeover(t.Context(), "", taskID, api.ClaimRequest{
			BranchMode:         "main-develop",
			ClientID:           "host-b",
			ExecutionID:        "competing-concurrent",
			Owner:              "codex",
			Decision:           "user:takeover",
			ExpectedGeneration: gen,
			ExpectedRevision:   rev,
		})
		if !api.IsCode(err, api.CodeLeaseActive) {
			t.Fatalf("second handler competing Takeover: got %v, want CodeLeaseActive", err)
		}
	})
}

// TestRecoveryLeaseGatePreservesCompletedReceiptReplay verifies PMQA-010:
// while an in-process recovery still owes lease confirmation
// (recoveryLeasePending=true), replaying an already-completed Claim or
// Takeover receipt with the same idempotency key returns the original grant
// (HTTP 200), whereas a new competing Takeover with a fresh key is refused
// with CodeNotReady and writes no receipt.
func TestRecoveryLeaseGatePreservesCompletedReceiptReplay(t *testing.T) {
	s, h, clock := openRecoveryTest(t, quietIndexLogger())
	proj, p, taskID := recoveryProject(t, s, h)
	task, _ := recoveryClaim(t, p, taskID)

	// Advance past TTL and perform an explicit Takeover with a known key so
	// its completed receipt is persisted on disk.
	clock.seconds.Add(int64(2 * api.DefaultTTL / time.Second))
	cB, err := client.New(h.URL, "host-b")
	if err != nil {
		t.Fatal(err)
	}
	cB.Retries = 0
	pB := cB.Project(proj.info.ID)
	takeoverKey := "replay-takeover-key-1"
	takeoverReq := api.ClaimRequest{
		BranchMode:         "main-develop",
		ClientID:           "host-b",
		ExecutionID:        "exec-host-b-gen2",
		Owner:              "codex",
		Decision:           "user:takeover-gen2",
		ExpectedGeneration: task.Claim.Generation,
		ExpectedRevision:   task.Revision,
	}
	grant1, err := pB.Takeover(t.Context(), takeoverKey, taskID, takeoverReq)
	if err != nil {
		t.Fatalf("initial takeover failed: %v", err)
	}
	if grant1.Claim.Generation != task.Claim.Generation+1 || grant1.Token == "" {
		t.Fatalf("unexpected initial takeover grant: %+v", grant1)
	}

	// Stage a prepared op and force Attempt 1 of tryIndexRebuild to settle
	// claims and then overrun TTL so the project sits in recovery backoff with
	// recoveryLeasePending=true (LeasesReady=false).
	rel := filepath.Join(".kander", "groups", serviceGroup, "replay-receipt.txt")
	writePrepared(t, proj.board, board.FileChange{Path: rel, After: "replayed"})
	clock.seconds.Add(int64(2 * api.DefaultTTL / time.Second))

	origRefresh := boundaryRefreshStartupLeases
	t.Cleanup(func() { boundaryRefreshStartupLeases = origRefresh })
	refreshCalls := 0
	boundaryRefreshStartupLeases = func(pr *project) error {
		refreshCalls++
		err := origRefresh(pr)
		if refreshCalls == 1 {
			clock.seconds.Add(int64(2 * api.DefaultTTL / time.Second))
		}
		return err
	}

	proj.mu.Lock()
	proj.indexRebuilding.Store(true)
	proj.indexWake = make(chan struct{}, 1)
	proj.mu.Unlock()

	if rebuilt, err := proj.tryIndexRebuild(); err == nil || rebuilt {
		t.Fatalf("attempt 1 must fail closed leaving recoveryLeasePending=true: rebuilt=%v err=%v", rebuilt, err)
	}
	proj.mu.Lock()
	if !proj.recoveryLeasePending {
		proj.mu.Unlock()
		t.Fatal("expected recoveryLeasePending=true during backoff")
	}
	proj.mu.Unlock()

	// 1. Same-key replay of the completed Takeover receipt during recovery
	// backoff MUST return the original generation-2 grant and token!
	replayed, err := pB.Takeover(t.Context(), takeoverKey, taskID, takeoverReq)
	if err != nil {
		t.Fatalf("same-key completed receipt replay during recovery backoff failed: %v", err)
	}
	if replayed.Claim.Generation != grant1.Claim.Generation || replayed.Token != grant1.Token {
		t.Fatalf("replayed grant mismatch: got gen=%d token=%q, want gen=%d token=%q",
			replayed.Claim.Generation, replayed.Token, grant1.Claim.Generation, grant1.Token)
	}

	// 2. A fresh-key competing Takeover during recovery backoff MUST still be
	// refused by requireRecoveryLeasesReady inside idempotentChecked with
	// CodeNotReady (and write no receipt, allowing retry with the same key).
	cC, err := client.New(h.URL, "host-c")
	if err != nil {
		t.Fatal(err)
	}
	cC.Retries = 0
	pC := cC.Project(proj.info.ID)
	freshKey := "fresh-takeover-during-backoff"
	freshReq := api.ClaimRequest{
		BranchMode:         "main-develop",
		ClientID:           "host-c",
		ExecutionID:        "exec-host-c-gen3",
		Owner:              "codex",
		Decision:           "user:competing-during-backoff",
		ExpectedGeneration: grant1.Claim.Generation,
		ExpectedRevision:   task.Revision + 1,
	}
	if _, err := pC.Takeover(t.Context(), freshKey, taskID, freshReq); !api.IsCode(err, api.CodeNotReady) {
		t.Fatalf("fresh-key takeover during recovery backoff: got %v, want CodeNotReady", err)
	}

	// 3. Complete Attempt 2 recovery; retrying freshKey now evaluates the live
	// refreshed lease (no stale receipt written!) and fails with CodeLeaseActive.
	if rebuilt, err := proj.tryIndexRebuild(); err != nil || !rebuilt {
		t.Fatalf("attempt 2 recovery failed: rebuilt=%v err=%v", rebuilt, err)
	}
	shown, err := p.Show(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	freshReq.ExpectedRevision = shown.Revision
	if _, err := pC.Takeover(t.Context(), freshKey, taskID, freshReq); !api.IsCode(err, api.CodeLeaseActive) {
		t.Fatalf("freshKey retry after recovery completion: got %v, want CodeLeaseActive", err)
	}
}

// TestCloseWaitsForServingActivationAndBlocksPostCloseLeaseWrites verifies
// PMQA-007: Server.Close waits for any in-flight refreshServingLeases barrier
// before releasing server.lock, and the barrier aborts remaining project
// refreshes under p.mu once closing is observed so no lease writes occur after
// Close returns.
func TestCloseWaitsForServingActivationAndBlocksPostCloseLeaseWrites(t *testing.T) {
	dataDir, alphaID, _, taskID, _, _, baseTime := setupTwoProjectClaimFixture(t)
	var curNanos atomic.Int64
	curNanos.Store(baseTime.UnixNano())
	clock := func() time.Time { return time.Unix(0, curNanos.Load()).UTC() }

	s, err := Open(Options{DataDir: dataDir, Now: clock, Logger: quietIndexLogger()})
	if err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(s.Handler())
	defer srv.Close()

	// Advance clock past TTL so first-request serving activation must refresh both projects.
	curNanos.Add(int64(2 * api.DefaultTTL))

	origRefresh := boundaryRefreshStartupLeases
	t.Cleanup(func() { boundaryRefreshStartupLeases = origRefresh })
	inBarrier := make(chan struct{})
	releaseBarrier := make(chan struct{})
	var releaseOnce sync.Once
	unblockBarrier := func() { releaseOnce.Do(func() { close(releaseBarrier) }) }
	// Registered AFTER defer srv.Close() (LIFO) so any early t.Fatalf unblocks
	// the first request before httptest.Server.Close drains connections.
	defer unblockBarrier()
	var barrierOnce sync.Once
	var closeReturned atomic.Bool
	var refreshCalls atomic.Int32
	var postCloseWrites atomic.Int32
	boundaryRefreshStartupLeases = func(pr *project) error {
		refreshCalls.Add(1)
		if closeReturned.Load() {
			postCloseWrites.Add(1)
		}
		barrierOnce.Do(func() {
			close(inBarrier)
			<-releaseBarrier
		})
		if closeReturned.Load() {
			postCloseWrites.Add(1)
		}
		return origRefresh(pr)
	}

	reqDone := make(chan struct{})
	go func() {
		defer close(reqDone)
		c, err := client.New(srv.URL, "host-b")
		if err != nil {
			return
		}
		c.Retries = 0
		_, _ = c.Project(alphaID).Show(t.Context(), taskID)
	}()

	select {
	case <-inBarrier:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for serving activation barrier entry")
	}

	closeDone := make(chan error, 1)
	go func() {
		err := s.Close()
		closeReturned.Store(true)
		closeDone <- err
	}()

	// Close MUST wait for the in-flight activation barrier instead of releasing
	// server.lock while the barrier is still running.
	select {
	case err := <-closeDone:
		t.Fatalf("Server.Close returned before in-flight serving activation finished: err=%v", err)
	case <-time.After(150 * time.Millisecond):
	}
	if _, openErr := Open(Options{DataDir: dataDir, Now: clock, Logger: quietIndexLogger()}); !errors.Is(openErr, ErrDataDirInUse) {
		t.Fatalf("expected ErrDataDirInUse while Close waits on activation barrier, got %v", openErr)
	}

	unblockBarrier()
	select {
	case err := <-closeDone:
		if err != nil {
			t.Fatalf("Server.Close error: %v", err)
		}
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for Server.Close after releasing activation barrier")
	}
	select {
	case <-reqDone:
	case <-time.After(5 * time.Second):
		t.Fatal("timed out waiting for first HTTP request goroutine to exit")
	}

	if postCloseWrites.Load() != 0 {
		t.Fatalf("observed %d lease refresh writes after Server.Close returned", postCloseWrites.Load())
	}
	// With closing=true observed before the second project, at most the first
	// project entered boundaryRefreshStartupLeases (and aborted inside startupLeases).
	if got := refreshCalls.Load(); got != 1 {
		t.Fatalf("refreshCalls = %d, want 1 (closing must stop subsequent project refreshes)", got)
	}

	// Now that Close released server.lock after draining activation, a fresh
	// Open on the same dataDir succeeds cleanly.
	s2, err := Open(Options{DataDir: dataDir, Now: clock, Logger: quietIndexLogger()})
	if err != nil {
		t.Fatalf("fresh Open after Close drained activation failed: %v", err)
	}
	if err := s2.Close(); err != nil {
		t.Fatal(err)
	}
}

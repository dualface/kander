package server

import (
	"bytes"
	"context"
	"errors"
	"net/http/httptest"
	"os"
	"path/filepath"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/statemachine/boardrecovery"
	"github.com/dualface/kander/v2/internal/statemachine/importleasepause"
	"github.com/dualface/kander/v2/internal/statemachine/serverclaim"
	"github.com/dualface/kander/v2/internal/statemachine/servergrouplease"
	"github.com/dualface/kander/v2/internal/statemachine/serverintegration"
)

func TestBoardRecoveryPreparedVsUnpartitionedAndTwoTierPreconditions(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, p, _ := recoveryProject(t, s, h)

	// Stage one valid prepared record and one already-committed record in pending/ (Unpartitioned).
	rel := filepath.Join(".kander", "groups", serviceGroup, "two-tier.txt")
	writePrepared(t, proj.board, board.FileChange{Path: rel, After: "replayed-content"})
	unpartPath := filepath.Join(proj.board, ".kander", "operations", "pending", "unpart-op.json")
	unpartRec := `{"schema":1,"operation_id":"unpart-op","phase":"committed"}` + "\n"
	if err := os.WriteFile(unpartPath, []byte(unpartRec), 0o600); err != nil {
		t.Fatal(err)
	}

	// Verify kernel two-tier distinction directly before driving shell.
	s0 := boardrecovery.State{
		Phase:          boardrecovery.ProjectPhaseRebuilding,
		Prepared:       true,
		Unpartitioned:  true,
		RecoverySettle: false,
		LeasesSettled:  true,
		IndexValid:     false,
		WorkerActive:   true,
	}
	s1, ok := boardrecovery.Step(s0, boardrecovery.ReplayStep{
		PreparedDeparted:      true,
		PreparedRemain:        false,
		UnpartitionedDeparted: false,
		UnpartitionedRemain:   true,
	}, boardrecovery.Params{})
	if !ok || s1.Prepared || !s1.Unpartitioned || !s1.RecoverySettle || s1.LeasesSettled {
		t.Fatalf("kernel ReplayStep unexpected: %+v %v", s1, ok)
	}
	if boardrecovery.LeasesReady(s1, boardrecovery.Params{}) {
		t.Fatal("LeasesReady must be false while RecoverySettle=true")
	}
	if !boardrecovery.CanSettleClaims(s1, boardrecovery.Params{}) {
		t.Fatal("Tier 1 CanSettleClaims must be true even while Unpartitioned=true")
	}
	s2, ok := boardrecovery.Step(s1, boardrecovery.SettleClaims{}, boardrecovery.Params{})
	if !ok || s2.RecoverySettle || s2.LeasesSettled {
		t.Fatalf("kernel SettleClaims unexpected: %+v %v", s2, ok)
	}
	if boardrecovery.LeasesReady(s2, boardrecovery.Params{}) {
		t.Fatal("LeasesReady must remain false until ConfirmRecoveryLeases succeeds")
	}
	if boardrecovery.CanReconcileIndex(s2, boardrecovery.Params{}) {
		t.Fatal("Tier 2 CanReconcileIndex must remain false while Unpartitioned=true")
	}
	if _, ok := boardrecovery.Step(s2, boardrecovery.FinishIndexRebuild{}, boardrecovery.Params{}); ok {
		t.Fatal("FinishIndexRebuild must be refused while Unpartitioned=true or LeasesSettled=false")
	}

	// Now drive the production tryIndexRebuild path through the exact two-tier boundary:
	// Pass 1 replays the prepared op (clearing after.Prepared) and leaves a committed
	// record in pending/ (after.Unpartitioned > 0) while returning nil (NO simulated error!):
	//   - Tier 1 (reconcileClaims + startupLeases) MUST run and clear recoverySettle=false.
	//   - Tier 2 (reconcileIndex + FinishIndexRebuild) MUST be blocked directly by
	//     boardRecoveryCanReconcile(state) receiving the real rescanned state (Unpartitioned=true).
	// Production-path bypass negative control:
	//   - Overriding boardRecoveryCanReconcile to return true causes reconcileIndex() to run
	//     while Unpartitioned > 0 (catching bypass immediately), and FinishIndexRebuild still
	//     refuses to transition to Ready unless also bypassed.
	// Pass 2 restores the real kernel and board.RecoverTransactionsContext, partitions the
	// remaining Unpartitioned op without setting recoverySettle, runs reconcileIndex once,
	// and transitions to Ready with indexWake=nil.
	reconcileCalls := 0
	s.indexFault = func(_ *project, phase string) error {
		if phase == "reconcile" {
			reconcileCalls++
		}
		return nil
	}
	defer func() { s.indexFault = nil }()

	origRecover := recoverBoardTransactionsFn
	t.Cleanup(func() { recoverBoardTransactionsFn = origRecover })
	leftoverPath := filepath.Join(proj.board, ".kander", "operations", "pending", "leftover-unpart.json")
	recoverBoardTransactionsFn = func(ctx context.Context, root string) error {
		if err := origRecover(ctx, root); err != nil {
			return err
		}
		return os.WriteFile(leftoverPath, []byte(`{"schema":1,"operation_id":"leftover-unpart","phase":"committed"}`+"\n"), 0o600)
	}

	proj.mu.Lock()
	proj.indexRebuilding.Store(true)
	proj.indexWake = make(chan struct{}, 1)
	proj.mu.Unlock()

	// Pass 1: recoverBoardTransactions returns (state{Unpartitioned: true}, true, nil).
	// boardRecoveryCanReconcile(state) blocks Tier 2 with zero simulated replay error.
	rebuilt, err := proj.tryIndexRebuild()
	if err == nil || rebuilt {
		t.Fatalf("pass 1 with residual Unpartitioned must be refused by CanReconcileIndex: rebuilt=%v err=%v", rebuilt, err)
	}
	proj.mu.Lock()
	if proj.recoverySettle {
		proj.mu.Unlock()
		t.Fatal("pass 1: Tier 1 reconcileClaims must have run and cleared recoverySettle=false even while Unpartitioned>0")
	}
	if !proj.indexRebuilding.Load() || proj.indexWake == nil {
		proj.mu.Unlock()
		t.Fatalf("pass 1: Tier 2 must stay rebuilding with active worker, rebuilding=%v wake=%v", proj.indexRebuilding.Load(), proj.indexWake != nil)
	}
	proj.mu.Unlock()
	if reconcileCalls != 0 {
		t.Fatalf("pass 1: reconcileIndex must NOT run while Unpartitioned>0 (calls=%d)", reconcileCalls)
	}

	// Production-path bypass negative control 1: with leftover-unpart.json still
	// sitting in pending/ and recover returning nil, bypassing CanReconcileIndex lets
	// reconcileIndex() run erroneously while Unpartitioned > 0, and FinishIndexRebuild
	// still catches the real state.Unpartitioned == true and refuses Ready.
	recoverBoardTransactionsFn = func(context.Context, string) error { return nil }
	origCanReconcile := boardRecoveryCanReconcile
	origStep := boardRecoveryStep
	boardRecoveryCanReconcile = func(boardrecovery.State, boardrecovery.Params) bool { return true }
	rebuilt, err = proj.tryIndexRebuild()
	boardRecoveryCanReconcile = origCanReconcile
	if reconcileCalls != 1 {
		t.Fatalf("bypass negative control 1: expected reconcileIndex to run when CanReconcileIndex is bypassed, got calls=%d err=%v", reconcileCalls, err)
	}
	if err == nil || rebuilt {
		t.Fatalf("bypass negative control 1: FinishIndexRebuild must still refuse Unpartitioned=true: rebuilt=%v err=%v", rebuilt, err)
	}

	// Production-path bypass negative control 2: bypassing CanReconcileIndex,
	// ConfirmRecoveryLeases, and FinishIndexRebuild erroneously transitions to
	// Ready while leftover-unpart remains.
	boardRecoveryCanReconcile = func(boardrecovery.State, boardrecovery.Params) bool { return true }
	boardRecoveryStep = func(st boardrecovery.State, ev boardrecovery.Event, p boardrecovery.Params) (boardrecovery.State, bool) {
		switch ev.(type) {
		case boardrecovery.ConfirmRecoveryLeases:
			st.LeasesSettled = true
			return st, true
		case boardrecovery.FinishIndexRebuild:
			st.Phase = boardrecovery.ProjectPhaseReady
			st.IndexValid = true
			st.WorkerActive = false
			return st, true
		}
		return origStep(st, ev, p)
	}
	rebuilt, err = proj.tryIndexRebuild()
	boardRecoveryCanReconcile = origCanReconcile
	boardRecoveryStep = origStep
	if err != nil || !rebuilt {
		t.Fatalf("bypass negative control 2: expected bypassed guards to falsely finish rebuild, got rebuilt=%v err=%v", rebuilt, err)
	}
	if _, statErr := os.Stat(leftoverPath); statErr != nil {
		t.Fatalf("bypass negative control 2: leftover-unpart.json should still sit in pending/: %v", statErr)
	}

	// Pass 2: restore real recoverBoardTransactionsFn and rebuilding state;
	// leftover-unpart departs (Unpartitioned -> 0, Prepared stays 0), Tier 2 succeeds cleanly.
	recoverBoardTransactionsFn = origRecover
	reconcileCalls = 0
	proj.mu.Lock()
	proj.indexRebuilding.Store(true)
	proj.indexWake = make(chan struct{}, 1)
	proj.mu.Unlock()
	rebuilt, err = proj.tryIndexRebuild()
	if err != nil || !rebuilt {
		t.Fatalf("pass 2 must partition leftover-unpart and finish Tier 2: rebuilt=%v err=%v", rebuilt, err)
	}
	if reconcileCalls != 1 {
		t.Fatalf("pass 2: expected exactly 1 reconcileIndex call, got %d", reconcileCalls)
	}
	proj.mu.Lock()
	if proj.recoverySettle || proj.indexRebuilding.Load() || proj.indexWake != nil {
		proj.mu.Unlock()
		t.Fatalf("pass 2 post-state mismatch: settle=%v rebuilding=%v wake=%v", proj.recoverySettle, proj.indexRebuilding.Load(), proj.indexWake != nil)
	}
	proj.mu.Unlock()

	waitForRecoveryList(t, p)
}

func TestBoardRecoveryHandOffDoesNotInterruptBackoff(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, _, _ := recoveryProject(t, s, h)

	rel := filepath.Join(".kander", "groups", serviceGroup, "handoff-test.txt")
	writePrepared(t, proj.board, board.FileChange{Path: rel, After: "hello"})

	// Case 1: WorkerActive == true -> handOffPreparedRecords must NOT wake the channel or mutate backoff.
	proj.mu.Lock()
	wake := make(chan struct{}, 1)
	proj.indexWake = wake
	proj.indexRebuilding.Store(true)
	if _, ok := boardrecovery.Step(proj.recoveryState(true, false), boardrecovery.HandOff{}, boardrecovery.Params{}); ok {
		proj.mu.Unlock()
		t.Fatal("kernel HandOff must refuse while WorkerActive=true")
	}
	proj.handOffPreparedRecords(errors.New("pending refusal"))
	select {
	case <-wake:
		proj.mu.Unlock()
		t.Fatal("handOffPreparedRecords interrupted worker retry backoff")
	default:
	}

	// Case 2: WorkerActive == false + prepared present -> HandOff accepted and index invalidated.
	proj.indexWake = nil
	proj.indexRebuilding.Store(false)
	if _, ok := boardrecovery.Step(proj.recoveryState(true, false), boardrecovery.HandOff{}, boardrecovery.Params{}); !ok {
		proj.mu.Unlock()
		t.Fatal("kernel HandOff must accept when WorkerActive=false and Prepared=true")
	}
	proj.handOffPreparedRecords(errors.New("pending refusal"))
	if !proj.indexRebuilding.Load() {
		proj.mu.Unlock()
		t.Fatal("handOffPreparedRecords did not invalidate index")
	}
	proj.indexRebuilding.Store(false)
	proj.mu.Unlock()
}

func TestBoardRecoveryWorkerExitAndReadyRecoverySettle(t *testing.T) {
	s, h, _ := openRecoveryTest(t, quietIndexLogger())
	proj, _, _ := recoveryProject(t, s, h)

	// Case 1: ready && !recoverySettle -> WorkerExit accepts, tryIndexRebuild exits cleanly without rebuilding.
	proj.mu.Lock()
	proj.indexRebuilding.Store(false)
	proj.recoverySettle = false
	proj.indexWake = make(chan struct{}, 1)
	if _, exit := boardrecovery.Step(proj.recoveryState(false, false), boardrecovery.WorkerExit{Closing: false}, boardrecovery.Params{}); !exit {
		proj.mu.Unlock()
		t.Fatal("kernel WorkerExit must accept on Ready && !RecoverySettle")
	}
	proj.mu.Unlock()
	rebuilt, err := proj.tryIndexRebuild()
	if err != nil || rebuilt {
		t.Fatalf("ready && !recoverySettle: rebuilt=%v err=%v, want false, nil", rebuilt, err)
	}
	proj.mu.Lock()
	if proj.indexWake != nil {
		proj.mu.Unlock()
		t.Fatal("tryIndexRebuild did not clear indexWake on early exit")
	}

	// Case 2: importBroken -> WorkerExit accepts, tryIndexRebuild exits cleanly.
	proj.importBroken = true
	proj.indexRebuilding.Store(true)
	proj.indexWake = make(chan struct{}, 1)
	if _, exit := boardrecovery.Step(proj.recoveryState(false, false), boardrecovery.WorkerExit{Closing: false}, boardrecovery.Params{}); !exit {
		proj.mu.Unlock()
		t.Fatal("kernel WorkerExit must accept on Broken")
	}
	proj.mu.Unlock()
	rebuilt, err = proj.tryIndexRebuild()
	if err != nil || rebuilt {
		t.Fatalf("importBroken: rebuilt=%v err=%v, want false, nil", rebuilt, err)
	}

	// Case 3: ready && recoverySettle (after FullImportReconciled) -> WorkerExit REFUSES,
	// tryIndexRebuild settles claims, reconciles index, and clears both recoverySettle and indexWake!
	proj.mu.Lock()
	proj.importBroken = false
	proj.indexRebuilding.Store(false)
	proj.recoverySettle = true
	proj.indexWake = make(chan struct{}, 1)
	if _, exit := boardrecovery.Step(proj.recoveryState(false, false), boardrecovery.WorkerExit{Closing: false}, boardrecovery.Params{}); exit {
		proj.mu.Unlock()
		t.Fatal("kernel WorkerExit must refuse on Ready && RecoverySettle")
	}
	proj.mu.Unlock()
	rebuilt, err = proj.tryIndexRebuild()
	if err != nil || !rebuilt {
		t.Fatalf("ready && recoverySettle: rebuilt=%v err=%v, want true, nil", rebuilt, err)
	}
	proj.mu.Lock()
	defer proj.mu.Unlock()
	if proj.recoverySettle || proj.indexWake != nil || proj.indexRebuilding.Load() {
		t.Fatalf("post-settle state dirty: recoverySettle=%v wake=%v rebuilding=%v",
			proj.recoverySettle, proj.indexWake != nil, proj.indexRebuilding.Load())
	}
}

func TestStartupLeasesPreventDowntimeTakeoverAcrossAllThreeKernels(t *testing.T) {
	r := newPauseRig(t)
	now := r.clock()
	renewedAt := now.Add(-10 * time.Second)
	origExpiry := now.Add(api.DefaultTTL)

	// 1. Existing task claim is already active from newPauseRig.
	// 2. Write an active group lease.
	const groupID = "20261210-startup-group"
	if err := ensureDir(r.p.root, servicePath("group-claims")); err != nil {
		t.Fatal(err)
	}
	groupRec := claimRecord{
		TaskID:      groupID,
		ClientID:    "host-a",
		ExecutionID: "coord-exec-a",
		Owner:       "codex",
		Generation:  1,
		TokenHash:   "hash-group",
		Status:      api.ClaimActive,
		ExpiresAt:   origExpiry,
		RenewedAt:   renewedAt,
	}
	if err := writeJSON(r.p.root, servicePath(groupClaimName(groupID)), groupRec); err != nil {
		t.Fatal(err)
	}

	// 3. Write an active integration target lease.
	intID := api.IntegrationID("refs/heads/v2")
	if err := ensureDir(r.p.root, servicePath(filepath.Join("integrations", intID))); err != nil {
		t.Fatal(err)
	}
	intRec := integrationRecord{
		Value: api.Integration{
			ID:                  intID,
			Phase:               "reserved",
			Status:              api.ClaimActive,
			Generation:          1,
			Revision:            1,
			ClientID:            "host-a",
			AuthorityGeneration: 1,
			ExpiresAt:           origExpiry,
			RenewedAt:           renewedAt,
			Request: api.IntegrationRequest{
				TargetRef:   "refs/heads/v2",
				Purpose:     "deliver",
				ExecutionID: "coord-exec-a",
			},
		},
		Hash: "hash-int",
	}
	if err := writeJSON(r.p.root, servicePath(integrationName(intID)), intRec); err != nil {
		t.Fatal(err)
	}

	// Simulate downtime longer than 2 * DefaultTTL across restart.
	r.now.Add(int64(3 * api.DefaultTTL))
	r.restart()
	afterRestart := r.clock()
	wantMinExpiry := afterRestart.Add(api.DefaultTTL)

	// Verify all three lease types were extended and kept RenewedAt unchanged.
	taskClaim, found, err := r.p.readClaim(r.task)
	if err != nil || !found || taskClaim.ExpiresAt.Before(wantMinExpiry) {
		t.Fatalf("task claim after restart: found=%v expires=%v want>=%v err=%v", found, taskClaim.ExpiresAt, wantMinExpiry, err)
	}
	gClaim, found, err := r.p.readGroupClaim(groupID)
	if err != nil || !found || gClaim.ExpiresAt.Before(wantMinExpiry) || !gClaim.RenewedAt.Equal(renewedAt) {
		t.Fatalf("group lease after restart: found=%v expires=%v renewed=%v err=%v", found, gClaim.ExpiresAt, gClaim.RenewedAt, err)
	}
	iRec, found, err := r.p.readIntegration(intID)
	if err != nil || !found || iRec.Value.ExpiresAt.Before(wantMinExpiry) || !iRec.Value.RenewedAt.Equal(renewedAt) {
		t.Fatalf("integration lease after restart: found=%v expires=%v renewed=%v err=%v", found, iRec.Value.ExpiresAt, iRec.Value.RenewedAt, err)
	}

	// Competing takeover on task claim is refused with CodeLeaseActive.
	other, err := client.New(r.h.URL, "host-b")
	if err != nil {
		t.Fatal(err)
	}
	_, err = other.Project(r.remote.ID()).Takeover(t.Context(), "", r.task, api.ClaimRequest{
		BranchMode:         "main-develop",
		ClientID:           "host-b",
		ExecutionID:        "competing-exec",
		Owner:              "codex",
		Decision:           "user:takeover",
		ExpectedGeneration: r.grant.Claim.Generation,
	})
	if !api.IsCode(err, api.CodeLeaseActive) {
		t.Fatalf("competing takeover after restart: got %v, want CodeLeaseActive", err)
	}

	// Negative control on kernels: without Startup{}, lapsed leases accept competing takeover/claim;
	// after Startup{}, all three kernels refuse competing acquisition.
	lapsedClaim := serverclaim.State{Held: true, Status: serverclaim.StatusActive, Gen: 1, Live: false}
	claimParams := serverclaim.Params{MaxGen: 4}
	if _, ok := serverclaim.Step(lapsedClaim, serverclaim.Takeover{Expected: 1, Fresh: true}, claimParams); !ok {
		t.Fatal("negative control: lapsed claim without Startup must allow Takeover")
	}
	extendedClaim, ok := serverclaim.Step(lapsedClaim, serverclaim.Startup{}, claimParams)
	if !ok || !extendedClaim.Live {
		t.Fatalf("ServerClaim.Startup failed: %+v %v", extendedClaim, ok)
	}
	if _, ok := serverclaim.Step(extendedClaim, serverclaim.Takeover{Expected: 1, Fresh: true}, claimParams); ok {
		t.Fatal("extended claim after Startup must refuse Takeover")
	}

	lapsedGroup := servergrouplease.State{Status: servergrouplease.StatusActive, Gen: 1, Live: false}
	extendedGroup, ok := servergrouplease.Step(lapsedGroup, servergrouplease.Startup{}, servergrouplease.Params{MaxGen: 4})
	if !ok || !extendedGroup.Live {
		t.Fatalf("ServerGroupLease.Startup failed: %+v %v", extendedGroup, ok)
	}
	lapsedInt := serverintegration.State{Status: serverintegration.StatusActive, Gen: 1, Rev: 1, Live: false, Phase: serverintegration.PhaseReserved}
	extendedInt, ok := serverintegration.Step(lapsedInt, serverintegration.Startup{}, serverintegration.Params{MaxGen: 4, MaxRev: 4, MaxAuth: 4})
	if !ok || !extendedInt.Live {
		t.Fatalf("ServerIntegration.Startup failed: %+v %v", extendedInt, ok)
	}
}

func TestStartupBoundaryRefreshSurvivesSlowIndexAndMultiProjectLoad(t *testing.T) {
	setup := func(t *testing.T) (dataDir string, alphaID, taskID string, gen uint64, baseTime time.Time) {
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
		// Give beta a strictly later CreatedAt so writeRegistry deterministically
		// orders [alpha, beta] in projects.json across restarts.
		setupNow = baseTime.Add(time.Second)
		if _, err := c.Register(t.Context(), "beta", "https://example.invalid/test/beta.git"); err != nil {
			t.Fatal(err)
		}
		setupNow = baseTime
		p := c.Project(alpha.ID)
		task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "feature", Slug: "slow-startup", Title: "Slow startup lease", Language: "en"})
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
		h.Close()
		if err := s.Close(); err != nil {
			t.Fatal(err)
		}
		// Remove both index files so the next Open recreates them sequentially during reconcileIndex.
		for _, name := range []string{"alpha", "beta"} {
			root := projectRoot(dataDir, name)
			for _, suffix := range []string{"", "-wal", "-shm"} {
				_ = os.Remove(filepath.Join(root, "index.sqlite"+suffix))
			}
		}
		return dataDir, alpha.ID, task.TaskID, grant.Claim.Generation, baseTime
	}

	makeSlowClock := func(dataDir string, baseTime time.Time) func() time.Time {
		alphaIdx := filepath.Join(projectRoot(dataDir, "alpha"), "index.sqlite")
		betaIdx := filepath.Join(projectRoot(dataDir, "beta"), "index.sqlite")
		return func() time.Time {
			_, betaErr := os.Stat(betaIdx)
			if betaErr == nil {
				// Both alpha and beta reached reconcileIndex: total 4*TTL elapsed since alpha's reconcileClaims.
				return baseTime.Add(4 * api.DefaultTTL)
			}
			_, alphaErr := os.Stat(alphaIdx)
			if alphaErr == nil {
				// alpha reached reconcileIndex: 2*TTL elapsed (> DefaultTTL).
				return baseTime.Add(2 * api.DefaultTTL)
			}
			return baseTime
		}
	}

	t.Run("protected_by_boundary_refresh", func(t *testing.T) {
		dataDir, alphaID, taskID, gen, baseTime := setup(t)
		clock := makeSlowClock(dataDir, baseTime)
		s, err := Open(Options{DataDir: dataDir, Now: clock, Logger: quietIndexLogger()})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		h := httptest.NewServer(s.Handler())
		defer h.Close()

		c, err := client.New(h.URL, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		p := c.Project(alphaID)
		// Immediately after Open (at T0 + 4*TTL), Show AND List must report ClaimActive.
		shown, err := p.Show(t.Context(), taskID)
		if err != nil {
			t.Fatal(err)
		}
		if shown.Claim == nil || shown.Claim.Status != api.ClaimActive {
			t.Fatalf("Show after slow startup: claim=%+v, want ClaimActive", shown.Claim)
		}
		wantMin := baseTime.Add(5 * api.DefaultTTL)
		if shown.Claim.ExpiresAt.Before(wantMin) {
			t.Fatalf("Show expiry=%v, want >= %v", shown.Claim.ExpiresAt, wantMin)
		}
		list, err := p.List(t.Context(), "")
		if err != nil {
			t.Fatal(err)
		}
		if len(list.Tasks) != 1 || list.Tasks[0].Claim == nil || list.Tasks[0].Claim.Status != api.ClaimActive {
			t.Fatalf("List (task index) after slow startup: tasks=%+v, want ClaimActive", list.Tasks)
		}
		// Competing takeover must be rejected with CodeLeaseActive.
		_, err = p.Takeover(t.Context(), "", taskID, api.ClaimRequest{
			BranchMode:         "main-develop",
			ClientID:           "host-b",
			ExecutionID:        "competing-exec",
			Owner:              "codex",
			Decision:           "user:takeover",
			ExpectedGeneration: gen,
		})
		if !api.IsCode(err, api.CodeLeaseActive) {
			t.Fatalf("competing takeover after slow startup: got %v, want CodeLeaseActive", err)
		}
	})

	t.Run("recovers_when_sibling_final_refresh_exceeds_ttl", func(t *testing.T) {
		dataDir, alphaID, taskID, gen, baseTime := setup(t)
		cur := baseTime
		clock := func() time.Time { return cur }

		// During project.open and Pass 1 of Server.load's publication barrier:
		// 1. After alpha's project.open finishes, beta opens and consumes 2*TTL (lapsing alpha).
		// 2. Pass 1 of enforceStartupLeasePublicationBarrier refreshes alpha at T0+2*TTL,
		//    and then a slow sibling final refresh on beta advances the clock by ANOTHER 2*TTL
		//    (exceeding alpha's 90s TTL after alpha's Pass 1 refresh!).
		// 3. Pass 2 detects that alpha (and beta) lapsed during Pass 1's sibling refresh,
		//    re-refreshes them, and publishes BOTH live at T0+4*TTL.
		origRefresh := boundaryRefreshStartupLeases
		betaFinalSlowOnce := false
		betaOpened := false
		boundaryRefreshStartupLeases = func(p *project) error {
			err := origRefresh(p)
			switch p.info.Name {
			case "beta":
				if !betaOpened {
					betaOpened = true
					// Simulate beta opening consuming 2*TTL after alpha opened.
					cur = cur.Add(2 * api.DefaultTTL)
					// Also lapse beta's own floor so beta participates in Pass 1 refresh.
					p.startupLeaseFloor = cur.Add(-time.Second)
				} else if !betaFinalSlowOnce {
					betaFinalSlowOnce = true
					// PMQA-002 attack: beta's Pass 1 final refresh consumes 2*TTL after alpha's Pass 1 refresh!
					cur = cur.Add(2 * api.DefaultTTL)
				}
			}
			return err
		}
		t.Cleanup(func() { boundaryRefreshStartupLeases = origRefresh })

		s, err := Open(Options{DataDir: dataDir, Now: clock, Logger: quietIndexLogger()})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		if !betaFinalSlowOnce {
			t.Fatal("test setup did not trigger sibling slow final refresh")
		}
		h := httptest.NewServer(s.Handler())
		defer h.Close()

		c, err := client.New(h.URL, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		p := c.Project(alphaID)
		shown, err := p.Show(t.Context(), taskID)
		if err != nil {
			t.Fatal(err)
		}
		if shown.Claim == nil || shown.Claim.Status != api.ClaimActive {
			t.Fatalf("after slow sibling final refresh, alpha Show claim=%+v, want ClaimActive", shown.Claim)
		}
		wantMin := cur.Add(api.DefaultTTL)
		if shown.Claim.ExpiresAt.Before(wantMin) {
			t.Fatalf("alpha expiry=%v, want >= %v", shown.Claim.ExpiresAt, wantMin)
		}
		_, err = p.Takeover(t.Context(), "", taskID, api.ClaimRequest{
			BranchMode:         "main-develop",
			ClientID:           "host-b",
			ExecutionID:        "competing-exec",
			Owner:              "codex",
			Decision:           "user:takeover",
			ExpectedGeneration: gen,
		})
		if !api.IsCode(err, api.CodeLeaseActive) {
			t.Fatalf("competing takeover after slow sibling final refresh: got %v, want CodeLeaseActive", err)
		}
	})

	t.Run("isolates_chronically_slow_project_when_final_refresh_always_exceeds_ttl", func(t *testing.T) {
		dataDir, alphaID, _, _, baseTime := setup(t)
		cur := baseTime
		clock := func() time.Time { return cur }

		// beta's final refresh ALWAYS takes 2*TTL (chronically slow). The publication
		// barrier must isolate beta into unopened (CodeNotReady) while re-refreshing
		// and serving healthy alpha live!
		origRefresh := boundaryRefreshStartupLeases
		boundaryRefreshStartupLeases = func(p *project) error {
			err := origRefresh(p)
			if p.info.Name == "beta" {
				cur = cur.Add(2 * api.DefaultTTL)
			}
			return err
		}
		t.Cleanup(func() { boundaryRefreshStartupLeases = origRefresh })

		s, err := Open(Options{DataDir: dataDir, Now: clock, Logger: quietIndexLogger()})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		h := httptest.NewServer(s.Handler())
		defer h.Close()

		c, err := client.New(h.URL, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		c.Retries = 0
		// Healthy alpha stays open and serving with live claims.
		list, err := c.Project(alphaID).List(t.Context(), "")
		if err != nil || len(list.Tasks) != 1 || list.Tasks[0].Claim == nil || list.Tasks[0].Claim.Status != api.ClaimActive {
			t.Fatalf("healthy alpha list: tasks=%+v err=%v", list, err)
		}
		// Chronically slow beta is isolated as unopened (CodeNotReady), never served lapsed.
		betaID := api.ProjectID("beta")
		if _, err := c.Project(betaID).List(t.Context(), ""); !api.IsCode(err, api.CodeNotReady) {
			t.Fatalf("chronically slow beta: got %v, want CodeNotReady", err)
		}
	})

	t.Run("partial_ttl_erosion_re_refreshes_above_half_ttl", func(t *testing.T) {
		dataDir, alphaID, taskID, gen, baseTime := setup(t)
		cur := baseTime
		clock := func() time.Time { return cur }

		// Simulate beta opening consuming 89s of alpha's 90s TTL (leaving only 1s!).
		// Because 1s <= ttl/2 (45s), startupLeaseHealthy is false and the publication
		// barrier MUST re-refresh alpha to a full TTL instead of passing with 1s left.
		origRefresh := boundaryRefreshStartupLeases
		erodedOnce := false
		boundaryRefreshStartupLeases = func(p *project) error {
			err := origRefresh(p)
			if p.info.Name == "beta" && !erodedOnce {
				erodedOnce = true
				cur = cur.Add(api.DefaultTTL - time.Second)
			}
			return err
		}
		t.Cleanup(func() { boundaryRefreshStartupLeases = origRefresh })

		s, err := Open(Options{DataDir: dataDir, Now: clock, Logger: quietIndexLogger()})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		h := httptest.NewServer(s.Handler())
		defer h.Close()

		c, err := client.New(h.URL, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		p := c.Project(alphaID)
		shown, err := p.Show(t.Context(), taskID)
		if err != nil {
			t.Fatal(err)
		}
		// Alpha must have been re-refreshed at cur (T0+89s) to >= T0+89s+90s, NOT left with 1s!
		wantMin := cur.Add(api.DefaultTTL)
		if shown.Claim == nil || shown.Claim.Status != api.ClaimActive || shown.Claim.ExpiresAt.Before(wantMin) {
			t.Fatalf("partial TTL erosion not refreshed: claim=%+v want expires>=%v", shown.Claim, wantMin)
		}
		_, err = p.Takeover(t.Context(), "", taskID, api.ClaimRequest{
			BranchMode:         "main-develop",
			ClientID:           "host-b",
			ExecutionID:        "competing-exec",
			Owner:              "codex",
			Decision:           "user:takeover",
			ExpectedGeneration: gen,
		})
		if !api.IsCode(err, api.CodeLeaseActive) {
			t.Fatalf("competing takeover after partial TTL erosion: got %v, want CodeLeaseActive", err)
		}
	})

	t.Run("run_foreground_refreshes_after_open_before_serve", func(t *testing.T) {
		dataDir, alphaID, taskID, gen, baseTime := setup(t)
		var curNanos atomic.Int64
		curNanos.Store(baseTime.UnixNano())
		clock := func() time.Time { return time.Unix(0, curNanos.Load()).UTC() }

		// Advance clock by 2*DefaultTTL inside options.Ready (AFTER Open() returned
		// and net.Listen + listen-record ran, BEFORE httpServer.Serve begins serving).
		// RunForeground's pre-Serve refreshServingLeases must restore > ttl/2 reserve
		// so the very first HTTP request sees ClaimActive and refuses Takeover.
		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		addrCh := make(chan string, 1)
		errCh := make(chan error, 1)
		go func() {
			errCh <- RunForeground(ctx, Options{
				DataDir: dataDir,
				Now:     clock,
				Logger:  quietIndexLogger(),
				Ready: func(listen string) {
					curNanos.Add(int64(2 * api.DefaultTTL))
					addrCh <- listen
				},
			}, "127.0.0.1:0")
		}()

		var addr string
		select {
		case addr = <-addrCh:
		case err := <-errCh:
			t.Fatalf("RunForeground exited before Ready: %v", err)
		case <-time.After(10 * time.Second):
			t.Fatal("timed out waiting for RunForeground Ready")
		}
		defer func() {
			cancel()
			if err := <-errCh; err != nil {
				t.Errorf("RunForeground shutdown error: %v", err)
			}
		}()

		c, err := client.New("http://"+addr, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		p := c.Project(alphaID)
		shown, err := p.Show(t.Context(), taskID)
		if err != nil {
			t.Fatal(err)
		}
		if shown.Claim == nil || shown.Claim.Status != api.ClaimActive {
			t.Fatalf("first Show after post-Open Ready delay: claim=%+v, want ClaimActive", shown.Claim)
		}
		wantMin := clock().Add(api.DefaultTTL)
		if shown.Claim.ExpiresAt.Before(wantMin) {
			t.Fatalf("first Show expiry=%v, want >= %v", shown.Claim.ExpiresAt, wantMin)
		}
		list, err := p.List(t.Context(), "")
		if err != nil || len(list.Tasks) != 1 || list.Tasks[0].Claim == nil || list.Tasks[0].Claim.Status != api.ClaimActive {
			t.Fatalf("first List after post-Open Ready delay: tasks=%+v err=%v", list, err)
		}
		_, err = p.Takeover(t.Context(), "", taskID, api.ClaimRequest{
			BranchMode:         "main-develop",
			ClientID:           "host-b",
			ExecutionID:        "competing-exec",
			Owner:              "codex",
			Decision:           "user:takeover",
			ExpectedGeneration: gen,
		})
		if !api.IsCode(err, api.CodeLeaseActive) {
			t.Fatalf("competing takeover after post-Open Ready delay: got %v, want CodeLeaseActive", err)
		}
	})

	t.Run("negative_control_bypassed_publication_barrier_lapses_and_allows_takeover", func(t *testing.T) {
		dataDir, alphaID, taskID, gen, baseTime := setup(t)
		origRefresh := boundaryRefreshStartupLeases
		origBarrier := enforceStartupLeaseBarrier
		boundaryRefreshStartupLeases = func(*project) error { return nil }
		enforceStartupLeaseBarrier = func(*Server, []api.Project) {}
		t.Cleanup(func() {
			boundaryRefreshStartupLeases = origRefresh
			enforceStartupLeaseBarrier = origBarrier
		})

		clock := makeSlowClock(dataDir, baseTime)
		s, err := Open(Options{DataDir: dataDir, Now: clock, Logger: quietIndexLogger()})
		if err != nil {
			t.Fatal(err)
		}
		defer func() { _ = s.Close() }()
		h := httptest.NewServer(s.Handler())
		defer h.Close()

		c, err := client.New(h.URL, "host-b")
		if err != nil {
			t.Fatal(err)
		}
		p := c.Project(alphaID)
		shown, err := p.Show(t.Context(), taskID)
		if err != nil {
			t.Fatal(err)
		}
		if shown.Claim == nil || shown.Claim.Status != api.ClaimLapsed {
			t.Fatalf("negative control: without publication barrier expected ClaimLapsed, got %+v", shown.Claim)
		}
		grant, err := p.Takeover(t.Context(), "", taskID, api.ClaimRequest{
			BranchMode:         "main-develop",
			ClientID:           "host-b",
			ExecutionID:        "competing-exec",
			Owner:              "codex",
			Decision:           "user:takeover",
			ExpectedGeneration: gen,
		})
		if err != nil || grant.Claim.Generation != gen+1 {
			t.Fatalf("negative control: without publication barrier expected competing takeover to succeed, got grant=%+v err=%v", grant, err)
		}
	})
}

func TestMultiProjectOpenFaultIsolationAndOfflineMaintainFailFast(t *testing.T) {
	f := newReopenFixture(t, true) // alpha has a prepared conflict; beta is healthy.

	// 1. Normal server open isolates alpha (unopened -> not_ready) while beta serves normally.
	s, err := Open(f.options)
	if err != nil {
		t.Fatalf("normal Open should isolate failing alpha, got error: %v", err)
	}
	h := httptest.NewServer(s.Handler())
	c, err := client.New(h.URL, "probe-host")
	if err != nil {
		t.Fatal(err)
	}
	c.Retries = 0
	if _, err := c.Project(f.alpha.ID).List(t.Context(), ""); !api.IsCode(err, api.CodeNotReady) {
		t.Fatalf("failing project alpha: got %v, want CodeNotReady", err)
	}
	betaInfo, err := s.projectByName("beta")
	if err != nil {
		t.Fatalf("healthy project beta lookup failed: %v", err)
	}
	if list, err := c.Project(betaInfo.ID).List(t.Context(), ""); err != nil || len(list.Tasks) != 1 {
		t.Fatalf("healthy project beta list failed: %+v %v", list, err)
	}
	h.Close()
	if err := s.Close(); err != nil {
		t.Fatal(err)
	}

	// 2. Offline Maintain targeting broken alpha fails fast (OpenFail{OfflineTarget: true} -> OpenFailed).
	initState := boardrecovery.Initial(boardrecovery.Params{})
	failedTarget, ok := boardrecovery.Step(initState, boardrecovery.OpenFail{OfflineTarget: true}, boardrecovery.Params{})
	if !ok || failedTarget.Phase != boardrecovery.ProjectPhaseOpenFailed {
		t.Fatalf("kernel OpenFail(true) mismatch: %+v %v", failedTarget, ok)
	}
	if _, err := Maintain(f.options, "alpha", false); err == nil {
		t.Fatal("offline Maintain on broken target alpha must fail fast")
	}

	// 3. Offline Maintain targeting healthy beta succeeds despite broken unrelated alpha.
	if _, err := Maintain(f.options, "beta", false); err != nil {
		t.Fatalf("offline Maintain on healthy beta failed due to broken alpha: %v", err)
	}

	// 4. Kernel ReopenPublish while closing discards without exposing ServesRequests.
	closingState, ok := boardrecovery.Step(initState, boardrecovery.ReopenPublish{Closing: true}, boardrecovery.Params{})
	if !ok || boardrecovery.ServesRequests(closingState, boardrecovery.Params{}) {
		t.Fatalf("ReopenPublish(closing=true) must not serve requests: %+v %v", closingState, ok)
	}
	openState, ok := boardrecovery.Step(initState, boardrecovery.ReopenPublish{Closing: false}, boardrecovery.Params{})
	if !ok || !boardrecovery.ServesRequests(openState, boardrecovery.Params{}) {
		t.Fatalf("ReopenPublish(closing=false) must serve requests: %+v %v", openState, ok)
	}
}

func TestImportLeasePauseSkipProtectionRefinesKernel(t *testing.T) {
	t.Run("skips_on_zero_held_import_pending_and_service_group_tx", func(t *testing.T) {
		r := newPauseRig(t)
		beforeBytes := r.claimFile()

		// 1. held == 0 -> ProjectPauseGate skips with zero writes.
		r.p.mu.Lock()
		r.p.pauseImportLeases(r.clock())
		r.p.mu.Unlock()
		if !bytes.Equal(r.claimFile(), beforeBytes) {
			t.Fatal("held == 0 modified lease file")
		}

		// 2. import-pending.json present -> ProjectPauseGate skips with zero writes.
		lockedAt := r.clock()
		r.now.Add(int64(pauseHeld))
		pendingPath := filepath.Join(r.p.root, "control", "import-pending.json")
		if err := os.WriteFile(pendingPath, []byte(`{"schema":2}`), 0o600); err != nil {
			t.Fatal(err)
		}
		r.p.mu.Lock()
		r.p.pauseImportLeases(lockedAt)
		r.p.mu.Unlock()
		if !bytes.Equal(r.claimFile(), beforeBytes) {
			t.Fatal("import-pending.json present modified lease file")
		}
		if err := os.Remove(pendingPath); err != nil {
			t.Fatal(err)
		}

		// 3. serviceGroup prepared tx present -> ProjectPauseGate skips with zero writes.
		writePreparedServiceGroupTx(t, r.p, "sg-pending-op")
		r.p.mu.Lock()
		r.p.pauseImportLeases(lockedAt)
		r.p.mu.Unlock()
		if !bytes.Equal(r.claimFile(), beforeBytes) {
			t.Fatal("serviceGroup prepared tx modified lease file")
		}
	})

	t.Run("pre_lock_expired_lease_stays_lapsed_while_active_shifts", func(t *testing.T) {
		r := newPauseRig(t)
		lockedAt := r.clock()

		// Add a second lease (group claim) that already expired BEFORE lockedAt.
		const expiredGroup = "20261210-lapsed-group"
		if err := ensureDir(r.p.root, servicePath("group-claims")); err != nil {
			t.Fatal(err)
		}
		expiredAt := lockedAt.Add(-time.Second)
		if err := writeJSON(r.p.root, servicePath(groupClaimName(expiredGroup)), claimRecord{
			TaskID:      expiredGroup,
			ClientID:    "host-a",
			ExecutionID: "old-coord",
			Owner:       "codex",
			Generation:  1,
			TokenHash:   "h",
			Status:      api.ClaimActive,
			ExpiresAt:   expiredAt,
			RenewedAt:   expiredAt.Add(-api.DefaultTTL),
		}); err != nil {
			t.Fatal(err)
		}

		r.now.Add(int64(pauseHeld))
		r.p.mu.Lock()
		r.p.pauseImportLeases(lockedAt)
		r.p.mu.Unlock()

		// Active task claim shifted by +pauseHeld.
		r.assertPaused()
		// Pre-lock expired group lease remained untouched.
		gotGroup, found, err := r.p.readGroupClaim(expiredGroup)
		if err != nil || !found || !gotGroup.ExpiresAt.Equal(expiredAt) {
			t.Fatalf("pre-lock expired group lease was modified: found=%v expires=%v want=%v err=%v",
				found, gotGroup.ExpiresAt, expiredAt, err)
		}
	})

	t.Run("negative_control_service_group_guard", func(t *testing.T) {
		blocked := importPauseDecision(importleasepause.ProjectPauseGate{
			HeldPositive:        true,
			ServiceGroupPending: true,
		})
		allowed := importPauseDecision(importleasepause.ProjectPauseGate{
			HeldPositive:        true,
			ServiceGroupPending: false,
		})
		if blocked != importleasepause.PauseDecisionSkip || allowed != importleasepause.PauseDecisionAllow {
			t.Fatalf("negative control mismatch: blocked=%v allowed=%v", blocked, allowed)
		}
	})
}

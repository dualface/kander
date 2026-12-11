package server

import (
	"context"
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"runtime"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/statemachine/servergcreceipt"
)

type serverGCStepRecord struct {
	before servergcreceipt.State
	event  servergcreceipt.Event
	after  servergcreceipt.State
	ok     bool
}

func recordServerGCSteps(t *testing.T) *[]serverGCStepRecord {
	t.Helper()
	var log []serverGCStepRecord
	prev := serverGCReceiptStepFunc
	serverGCReceiptStepFunc = func(s servergcreceipt.State, e servergcreceipt.Event, p servergcreceipt.Params) (servergcreceipt.State, bool) {
		next, ok := prev(s, e, p)
		log = append(log, serverGCStepRecord{before: s, event: e, after: next, ok: ok})
		return next, ok
	}
	t.Cleanup(func() { serverGCReceiptStepFunc = prev })
	return &log
}

func TestServerGCReceiptKernelLazyShortCircuitZeroScans(t *testing.T) {
	f := newGCFixture(t)
	a := f.project("demo")
	p := gcProject(t, f, "demo")
	archived := gcArchivedCard(t, a, "lazy-arch", "")
	now := f.clock.now().UTC()

	var scanCalls atomic.Int32
	prevScan := gcScan
	t.Cleanup(func() { gcScan = prevScan })
	gcScan = func(root string) (board.Board, error) {
		scanCalls.Add(1)
		return prevScan(root)
	}

	shortCircuitCases := []struct {
		name string
		r    receipt
		want bool
	}{
		{
			name: "pending status",
			r:    receipt{Operation: "move:" + archived, Status: receiptPending, HTTP: http.StatusOK, CreatedAt: now.Add(-48 * time.Hour)},
			want: false,
		},
		{
			name: "zero CreatedAt",
			r:    receipt{Operation: "move:" + archived, Status: receiptDone, HTTP: http.StatusOK},
			want: false,
		},
		{
			name: "liveness young",
			r:    receipt{Operation: "observation:" + archived, Status: receiptDone, HTTP: http.StatusOK, CreatedAt: now.Add(-2 * time.Hour)},
			want: false,
		},
		{
			name: "liveness due",
			r:    receipt{Operation: "group-observation:20261210-g-group", Status: receiptDone, HTTP: http.StatusOK, CreatedAt: now.Add(-25 * time.Hour)},
			want: true,
		},
		{
			name: "age below olderThan",
			r:    receipt{Operation: "move:" + archived, Status: receiptDone, HTTP: http.StatusOK, CreatedAt: now.Add(-30 * time.Minute)},
			want: false,
		},
		{
			name: "group-release empty group",
			r:    receipt{Operation: "group-release:", Status: receiptDone, HTTP: http.StatusOK, CreatedAt: now.Add(-48 * time.Hour)},
			want: false,
		},
		{
			name: "group-release non-200 HTTP",
			r:    receipt{Operation: "group-release:20261210-g-group", Status: receiptDone, HTTP: http.StatusConflict, CreatedAt: now.Add(-48 * time.Hour)},
			want: false,
		},
		{
			name: "unbound operation new",
			r:    receipt{Operation: "new:" + archived, Status: receiptDone, HTTP: http.StatusCreated, CreatedAt: now.Add(-48 * time.Hour)},
			want: false,
		},
		{
			name: "unbound operation issue-import",
			r:    receipt{Operation: "issue-import:owner/repo#1", Status: receiptDone, HTTP: http.StatusOK, CreatedAt: now.Add(-48 * time.Hour)},
			want: false,
		},
		{
			name: "unbound operation group-claim",
			r:    receipt{Operation: "group-claim:20261210-g-group", Status: receiptDone, HTTP: http.StatusOK, CreatedAt: now.Add(-48 * time.Hour)},
			want: false,
		},
	}

	for _, tc := range shortCircuitCases {
		t.Run(tc.name, func(t *testing.T) {
			scanCalls.Store(0)
			facts := &bindingFacts{board: p.board}
			got, err := receiptDue(tc.r, now, time.Hour, facts)
			if err != nil || got != tc.want {
				t.Fatalf("receiptDue = (%v, %v), want (%v, nil)", got, err, tc.want)
			}
			if n := scanCalls.Load(); n != 0 {
				t.Fatalf("lazy short-circuit violated: gcScan called %d times, want 0", n)
			}
		})
	}

	// Non-short-circuiting task operation MUST trigger gcScan once and decide via CheckDue.
	scanCalls.Store(0)
	facts := &bindingFacts{board: p.board}
	due, err := receiptDue(receipt{Operation: "move:" + archived, Status: receiptDone, HTTP: http.StatusOK, CreatedAt: now.Add(-48 * time.Hour)}, now, time.Hour, facts)
	if err != nil || !due || scanCalls.Load() != 1 {
		t.Fatalf("archived move: due=%v err=%v scans=%d", due, err, scanCalls.Load())
	}
	// Second lookup reuses cached scan.
	due2, err := receiptDue(receipt{Operation: "claim:" + archived, Status: receiptDone, HTTP: http.StatusOK, CreatedAt: now.Add(-48 * time.Hour)}, now, time.Hour, facts)
	if err != nil || !due2 || scanCalls.Load() != 1 {
		t.Fatalf("cached claim: due=%v err=%v scans=%d", due2, err, scanCalls.Load())
	}
}

func TestServerGCReceiptKernelRefinementAndPreGuards(t *testing.T) {
	t.Run("import-pending.json skips project with zero receipt mutations", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "imp-pend", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		if err := os.WriteFile(filepath.Join(p.root, "control", "import-pending.json"), []byte("{}\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		steps := recordServerGCSteps(t)
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil || len(rep.Projects[0].Errors) == 0 || !fileExists(receiptNamePath(p.root, name)) {
			t.Fatalf("import-pending should skip and preserve receipt: rep=%+v err=%v", rep, err)
		}
		if len(*steps) == 0 || (*steps)[0].ok {
			t.Fatalf("expected refused StageIntent{ImportPend:true}, got %+v", *steps)
		}
	})

	t.Run("prepared board transaction refuses receipt stage with zero writes", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "tx-pend", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		opsDir := filepath.Join(p.board, ".kander", "operations")
		if err := os.MkdirAll(opsDir, 0o700); err != nil {
			t.Fatal(err)
		}
		raw, _ := json.Marshal(board.OperationRecord{Schema: 1, ID: "op-prepared-gc", Phase: "prepared"})
		if err := os.WriteFile(filepath.Join(opsDir, "op-prepared-gc.json"), raw, 0o600); err != nil {
			t.Fatal(err)
		}
		steps := recordServerGCSteps(t)
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil || len(receiptErrors(rep.Projects[0])) == 0 || !fileExists(receiptNamePath(p.root, name)) {
			t.Fatalf("prepared tx should keep receipt: rep=%+v err=%v", rep, err)
		}
		var sawRefused bool
		for _, rec := range *steps {
			if ev, ok := rec.event.(servergcreceipt.StageIntent); ok && ev.TxPending && !rec.ok {
				sawRefused = true
			}
		}
		if !sawRefused {
			t.Fatalf("expected refused StageIntent{TxPending:true}, steps=%+v", *steps)
		}
	})
}

func TestServerGCReceiptKernelShardRecoveryHandoffAndLockBusy(t *testing.T) {
	t.Run("not-due intent member settles without decided and hands off to new scan", func(t *testing.T) {
		f := newGCFixture(t)
		a := f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		card := gcArchivedCard(t, a, "handoff-notdue", "")
		// Receipt is 3h old: not due under recorded 10h retention, but due under new scan's 1h retention!
		name := writeReceipt(t, f.s, "demo", receipt{
			Key:       "notdue-handoff",
			Operation: "move:" + card,
			Digest:    "d",
			Status:    receiptDone,
			HTTP:      http.StatusOK,
			CreatedAt: f.clock.now().UTC().Add(-3 * time.Hour),
		})
		member := intentMember(t, p.root, name, "10h")
		if err := writeReceiptIntent(p.root, receiptIntent{Schema: 1, Receipts: []receiptIntentMember{member}}); err != nil {
			t.Fatal(err)
		}
		steps := recordServerGCSteps(t)
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		got := rep.Projects[0].Receipts
		// Shard settles member under 10h (!due, Settled=1, NOT decided), then new scan removes it under 1h (Files=1)!
		if got.Settled != 1 || got.Files != 1 || fileExists(receiptNamePath(p.root, name)) {
			t.Fatalf("expected shard settle + scan handoff removal, got %+v", rep.Projects[0])
		}
		if _, found := readIntent(t, p.root); found {
			t.Fatal("intent must be removed after convergence")
		}
		var sawHandoff bool
		for _, rec := range *steps {
			if _, ok := rec.event.(servergcreceipt.ResumeShardMember); ok && servergcreceipt.HandsOffToScan(rec.after, serverGCReceiptParams) {
				sawHandoff = true
			}
		}
		if !sawHandoff {
			t.Fatal("expected kernel HandsOffToScan == true for !due intent member")
		}
	})

	t.Run("damaged receipt in intent settles without decided and hands off to scan as kept", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "dmg-handoff", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		member := intentMember(t, p.root, name, "1h")
		if err := writeReceiptIntent(p.root, receiptIntent{Schema: 1, Receipts: []receiptIntentMember{member}}); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(receiptNamePath(p.root, name), []byte("{corrupt"), 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		got := rep.Projects[0].Receipts
		if got.Settled != 1 || len(got.Kept) != 1 || !strings.Contains(got.Kept[0].Reason, "damaged receipt") {
			t.Fatalf("expected shard settle + scan damaged kept, got %+v", rep.Projects[0])
		}
		if _, found := readIntent(t, p.root); found {
			t.Fatal("intent must be cleared after damaged member handoff")
		}
	})

	t.Run("LockBusy mid-shard preserves current member and remaining suffix", func(t *testing.T) {
		f := newGCFixture(t)
		a := f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		card := gcArchivedCard(t, a, "busy-shard", "")
		n0 := writeReceipt(t, f.s, "demo", receipt{Key: "s0", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		n1 := writeReceipt(t, f.s, "demo", receipt{Key: "s1", Operation: "move:" + card, Digest: "d", Status: receiptDone, HTTP: 200, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		n2 := writeReceipt(t, f.s, "demo", receipt{Key: "s2", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		m0 := intentMember(t, p.root, n0, "1h")
		m1 := intentMember(t, p.root, n1, "1h")
		m2 := intentMember(t, p.root, n2, "1h")
		if err := writeReceiptIntent(p.root, receiptIntent{Schema: 1, Receipts: []receiptIntentMember{m0, m1, m2}}); err != nil {
			t.Fatal(err)
		}

		// Inject board.lock_busy when gcScan runs (triggered on m1, after m0 liveness succeeded!).
		prevScan := gcScan
		t.Cleanup(func() { gcScan = prevScan })
		gcScan = func(string) (board.Board, error) {
			return board.Board{}, boardLockBusyErr(t, p.board)
		}
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Projects[0].Receipts.Files != 1 || len(receiptErrors(rep.Projects[0])) == 0 {
			t.Fatalf("expected 1 removed + lock_busy stop, got %+v", rep.Projects[0])
		}
		intent, found := readIntent(t, p.root)
		if !found || len(intent.Receipts) != 2 || intent.Receipts[0] != m1 || intent.Receipts[1] != m2 {
			t.Fatalf("LockBusy must preserve current member and suffix: %+v", intent)
		}

		// Restore scan: next GC converges completely.
		gcScan = prevScan
		rep, err = f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil || rep.Incomplete() || rep.Projects[0].Receipts.Files != 2 {
			t.Fatalf("recovery after LockBusy failed: %+v %v", rep, err)
		}
		if _, found := readIntent(t, p.root); found {
			t.Fatal("intent must be gone after recovery")
		}
	})

	t.Run("unreadable staged receipt stays in intent until readable again then converges", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires non-root Unix file permissions")
		}
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "unreadable-rec", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		member := intentMember(t, p.root, name, "1h")
		if err := writeReceiptIntent(p.root, receiptIntent{Schema: 1, Receipts: []receiptIntentMember{member}}); err != nil {
			t.Fatal(err)
		}
		recPath := receiptNamePath(p.root, name)
		if err := os.Chmod(recPath, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(recPath, 0o600) })

		// While unreadable: receipt stays on disk and remains in gc-receipts.json.
		repBlocked, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if repBlocked.Projects[0].Receipts.Files != 0 || !fileExists(recPath) {
			t.Fatalf("unreadable receipt must not be deleted: %+v", repBlocked.Projects[0])
		}
		if intent, found := readIntent(t, p.root); !found || len(intent.Receipts) != 1 || intent.Receipts[0] != member {
			t.Fatalf("unreadable receipt must remain in gc-receipts.json: found=%v intent=%+v", found, intent)
		}

		// Restore readability (recoverReadable): next GC MUST re-check current facts via CheckDue before removing!
		if err := os.Chmod(recPath, 0o600); err != nil {
			t.Fatal(err)
		}
		steps := recordServerGCSteps(t)
		repDone, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil || repDone.Incomplete() || repDone.Projects[0].Receipts.Files != 1 || fileExists(recPath) {
			t.Fatalf("recovery after readability restored failed: rep=%+v err=%v", repDone, err)
		}
		if _, found := readIntent(t, p.root); found {
			t.Fatal("intent must be removed after readability recovery converges")
		}
		var sawCheckDueBeforeResume, sawResumeAfterCheck bool
		for _, rec := range *steps {
			switch rec.event.(type) {
			case servergcreceipt.CheckDue:
				if rec.ok && rec.after.DueState == servergcreceipt.DueVerdictDue {
					sawCheckDueBeforeResume = true
				}
			case servergcreceipt.ResumeShardMember:
				if sawCheckDueBeforeResume && rec.ok && rec.before.DueState == servergcreceipt.DueVerdictDue && rec.after.File == servergcreceipt.ReceiptFileStateAbsent {
					sawResumeAfterCheck = true
				}
			}
		}
		if !sawCheckDueBeforeResume || !sawResumeAfterCheck {
			t.Fatalf("recovery after readability restored must re-run CheckDue before ResumeShardMember deletion: check=%v resume=%v", sawCheckDueBeforeResume, sawResumeAfterCheck)
		}
	})

	t.Run("unreadable staged receipt whose current facts are notDue hands off to scan without deletion", func(t *testing.T) {
		if runtime.GOOS == "windows" || os.Geteuid() == 0 {
			t.Skip("requires non-root Unix file permissions")
		}
		f := newGCFixture(t)
		a := f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		card := gcArchivedCard(t, a, "unreadable-notdue", "")
		// Receipt is 3h old: staged with 10h retention (notDue on current facts) -> must NOT delete under stale pre-crash due!
		name := writeReceipt(t, f.s, "demo", receipt{
			Key:       "unreadable-notdue",
			Operation: "move:" + card,
			Digest:    "d",
			Status:    receiptDone,
			HTTP:      http.StatusOK,
			CreatedAt: f.clock.now().UTC().Add(-3 * time.Hour),
		})
		member := intentMember(t, p.root, name, "10h")
		if err := writeReceiptIntent(p.root, receiptIntent{Schema: 1, Receipts: []receiptIntentMember{member}}); err != nil {
			t.Fatal(err)
		}
		recPath := receiptNamePath(p.root, name)
		if err := os.Chmod(recPath, 0); err != nil {
			t.Fatal(err)
		}
		t.Cleanup(func() { _ = os.Chmod(recPath, 0o600) })

		// While unreadable: preserved in intent.
		if _, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "10h", LogKeep: 1 << 20}); err != nil {
			t.Fatal(err)
		}
		if !fileExists(recPath) {
			t.Fatal("unreadable file must stay on disk")
		}
		// Restore readability under 10h retention: re-evaluation sees DueVerdictNotDue, hands off to scan, keeps file on disk!
		if err := os.Chmod(recPath, 0o600); err != nil {
			t.Fatal(err)
		}
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "10h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Projects[0].Receipts.Settled != 1 || rep.Projects[0].Receipts.Files != 0 || !fileExists(recPath) {
			t.Fatalf("recovered notDue receipt must settle and hand off without deletion: %+v", rep.Projects[0])
		}
		if _, found := readIntent(t, p.root); found {
			t.Fatal("intent must be cleared after notDue handoff")
		}
	})

	t.Run("DryRun writes neither intent nor deletes receipts", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "dry-zero", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: true, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil || rep.Projects[0].Receipts.Files != 1 {
			t.Fatalf("dry run plan: %+v %v", rep, err)
		}
		if _, found := readIntent(t, p.root); found || !fileExists(receiptNamePath(p.root, name)) {
			t.Fatal("dry run mutated intent or receipt file")
		}
	})

	t.Run("protective compaction classification routes through ReviewCompaction.IsProtectiveOnly", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, func(context.Context, string, board.CompactionOptions) (board.CompactionReport, error) {
			return board.CompactionReport{
				Skipped: []board.SkippedRun{
					{RunID: "keep-protective", Conditions: []board.CompactionCondition{board.CompactionRunLock, board.CompactionRemoval}, Reason: "busy lock"},
					{RunID: "ignore-normal", Conditions: []board.CompactionCondition{board.CompactionRetention}, Reason: "inside retention"},
					{RunID: "ignore-mixed", Conditions: []board.CompactionCondition{board.CompactionRunFinal, board.CompactionSuccessor}, Reason: "mixed"},
					{RunID: "ignore-unknown", Conditions: []board.CompactionCondition{board.CompactionCondition(99)}, Reason: "unknown"},
				},
			}, nil
		})
		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: true, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		kept := rep.Projects[0].Compaction.Kept
		if len(kept) != 1 || kept[0].ID != "keep-protective" {
			t.Fatalf("expected only keep-protective, got %+v", kept)
		}
	})
}

func boardLockBusyErr(t *testing.T, boardRoot string) error {
	t.Helper()
	// Produce a real board.lock_busy error by attempting NoWait compaction while holding board.lock.
	f, err := os.OpenFile(filepath.Join(boardRoot, ".kander", "locks", "board.lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		// Fall back to direct error returned by board.CompactReviewRuns on locked board if locks dir missing.
		if mkErr := os.MkdirAll(filepath.Join(boardRoot, ".kander", "locks"), 0o700); mkErr != nil {
			t.Fatal(mkErr)
		}
		f, err = os.OpenFile(filepath.Join(boardRoot, ".kander", "locks", "board.lock"), os.O_CREATE|os.O_RDWR, 0o600)
		if err != nil {
			t.Fatal(err)
		}
	}
	defer f.Close()
	// Obtain a genuine LockBusy error via board.WithTransaction holding ExclusiveBoard.
	busyCh := make(chan error, 1)
	err = board.WithTransaction(boardRoot, board.LockScope{ExclusiveBoard: true}, func(*board.Transaction) error {
		_, e := board.ScanNoWait(boardRoot)
		busyCh <- e
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	busyErr := <-busyCh
	if !board.LockBusy(busyErr) {
		if runtime.GOOS == "windows" {
			t.Skip("same-process lock contention behaves differently on Windows")
		}
		t.Fatalf("expected board.LockBusy error, got %v", busyErr)
	}
	return busyErr
}

func TestServerGCReceiptKernelGuardNegativeControls(t *testing.T) {
	t.Run("mutating StageIntent DryRun guard causes DryRun to write gc-receipts.json on disk", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "neg-dry", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})

		prevRemove := receiptRemoveStep
		t.Cleanup(func() { receiptRemoveStep = prevRemove })
		receiptRemoveStep = func(string) error { return os.ErrPermission }

		prev := serverGCReceiptStepFunc
		serverGCReceiptStepFunc = func(s servergcreceipt.State, e servergcreceipt.Event, pr servergcreceipt.Params) (servergcreceipt.State, bool) {
			if ev, ok := e.(servergcreceipt.StageIntent); ok {
				ev.DryRun = false
				return prev(s, ev, pr)
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCReceiptStepFunc = prev }()

		_, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: true, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		// Verify real disk effect: gc-receipts.json was actually written during DryRun!
		intent, found := readIntent(t, p.root)
		if !found || len(intent.Receipts) != 1 || intent.Receipts[0].Name != name {
			t.Fatalf("negative control failed: mutating StageIntent DryRun guard did not write gc-receipts.json on disk: found=%v intent=%+v", found, intent)
		}
	})

	t.Run("refusing StageIntent on non-DryRun writes no intent and unlinks no receipt", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "neg-stage-refuse", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})

		prev := serverGCReceiptStepFunc
		serverGCReceiptStepFunc = func(s servergcreceipt.State, e servergcreceipt.Event, pr servergcreceipt.Params) (servergcreceipt.State, bool) {
			if _, ok := e.(servergcreceipt.StageIntent); ok {
				return s, false
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCReceiptStepFunc = prev }()

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if len(receiptErrors(rep.Projects[0])) == 0 || rep.Projects[0].Receipts.Files != 0 {
			t.Fatalf("refused StageIntent must report error and delete nothing: %+v", rep.Projects[0])
		}
		if _, found := readIntent(t, p.root); found {
			t.Fatal("refused StageIntent must NOT write gc-receipts.json")
		}
		if !fileExists(receiptNamePath(p.root, name)) {
			t.Fatal("refused StageIntent must NOT unlink receipt file on disk")
		}
	})

	t.Run("refusing RemoveInBatch keeps receipt intact on disk and in intent", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "neg-batch-auth", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})

		prev := serverGCReceiptStepFunc
		serverGCReceiptStepFunc = func(s servergcreceipt.State, e servergcreceipt.Event, pr servergcreceipt.Params) (servergcreceipt.State, bool) {
			if _, ok := e.(servergcreceipt.RemoveInBatch); ok {
				return s, false
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCReceiptStepFunc = prev }()

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Projects[0].Receipts.Files != 0 || !fileExists(receiptNamePath(p.root, name)) {
			t.Fatalf("refused RemoveInBatch must not unlink receipt on disk: %+v", rep.Projects[0])
		}
		intent, found := readIntent(t, p.root)
		if !found || len(intent.Receipts) != 1 || intent.Receipts[0].Name != name {
			t.Fatalf("refused RemoveInBatch must keep member in gc-receipts.json: found=%v intent=%+v", found, intent)
		}
	})

	t.Run("refusing ResumeShardMember keeps staged receipt intact on disk", func(t *testing.T) {
		f := newGCFixture(t)
		f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "neg-shard-auth", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		member := intentMember(t, p.root, name, "1h")
		if err := writeReceiptIntent(p.root, receiptIntent{Schema: 1, Receipts: []receiptIntentMember{member}}); err != nil {
			t.Fatal(err)
		}

		prev := serverGCReceiptStepFunc
		serverGCReceiptStepFunc = func(s servergcreceipt.State, e servergcreceipt.Event, pr servergcreceipt.Params) (servergcreceipt.State, bool) {
			if _, ok := e.(servergcreceipt.ResumeShardMember); ok {
				return s, false
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCReceiptStepFunc = prev }()

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", DryRun: false, OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		if rep.Projects[0].Receipts.Files != 0 || !fileExists(receiptNamePath(p.root, name)) {
			t.Fatalf("refused ResumeShardMember must not unlink staged receipt: %+v", rep.Projects[0])
		}
		intent, found := readIntent(t, p.root)
		if !found || len(intent.Receipts) != 1 || intent.Receipts[0].Name != name {
			t.Fatalf("refused ResumeShardMember must preserve intent member: found=%v intent=%+v", found, intent)
		}
	})

	t.Run("clearing StoppedBusy on LockBusy breaks shard suffix preservation", func(t *testing.T) {
		f := newGCFixture(t)
		a := f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		card := gcArchivedCard(t, a, "neg-busy-sfx", "")
		n0 := writeReceipt(t, f.s, "demo", receipt{Key: "nb0", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		n1 := writeReceipt(t, f.s, "demo", receipt{Key: "nb1", Operation: "move:" + card, Digest: "d", Status: receiptDone, HTTP: 200, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		n2 := writeReceipt(t, f.s, "demo", receipt{Key: "nb2", Operation: "observation:20261101-a-task", Digest: "d", Status: receiptDone, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)})
		m0 := intentMember(t, p.root, n0, "1h")
		m1 := intentMember(t, p.root, n1, "1h")
		m2 := intentMember(t, p.root, n2, "1h")
		if err := writeReceiptIntent(p.root, receiptIntent{Schema: 1, Receipts: []receiptIntentMember{m0, m1, m2}}); err != nil {
			t.Fatal(err)
		}

		prevScan := gcScan
		t.Cleanup(func() { gcScan = prevScan })
		gcScan = func(string) (board.Board, error) {
			return board.Board{}, boardLockBusyErr(t, p.board)
		}
		prev := serverGCReceiptStepFunc
		serverGCReceiptStepFunc = func(s servergcreceipt.State, e servergcreceipt.Event, pr servergcreceipt.Params) (servergcreceipt.State, bool) {
			next, ok := prev(s, e, pr)
			if ev, isRes := e.(servergcreceipt.ResumeShardMember); isRes && ev.LockBusy {
				next.StoppedBusy = false
			}
			return next, ok
		}
		defer func() { serverGCReceiptStepFunc = prev }()

		_, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		// Without StoppedBusy, the shard did NOT stop at m1 and deleted suffix member n2!
		if fileExists(receiptNamePath(p.root, n2)) {
			t.Fatal("negative control failed: clearing StoppedBusy did not continue into shard suffix")
		}
	})

	t.Run("mutating CheckDue HttpOK guard marks HTTP 409 group-release as due", func(t *testing.T) {
		f := newGCFixture(t)
		a := f.project("demo")
		p := gcProject(t, f, "demo")
		const group = "20261210-neg-group"
		gcArchivedCard(t, a, "neg-grp-card", group)
		r := receipt{Operation: "group-release:" + group, Status: receiptDone, HTTP: http.StatusConflict, CreatedAt: f.clock.now().UTC().Add(-48 * time.Hour)}
		// Baseline refuses HTTP 409.
		if due, err := receiptDue(r, f.clock.now(), time.Hour, &bindingFacts{board: p.board}); err != nil || due {
			t.Fatalf("baseline must keep non-200 group-release: due=%v err=%v", due, err)
		}
		prev := serverGCReceiptStepFunc
		serverGCReceiptStepFunc = func(s servergcreceipt.State, e servergcreceipt.Event, pr servergcreceipt.Params) (servergcreceipt.State, bool) {
			if ev, ok := e.(servergcreceipt.CheckDue); ok {
				ev.HttpOK = true
				return prev(s, ev, pr)
			}
			return prev(s, e, pr)
		}
		defer func() { serverGCReceiptStepFunc = prev }()

		if due, err := receiptDue(r, f.clock.now(), time.Hour, &bindingFacts{board: p.board}); err != nil || !due {
			t.Fatalf("negative control failed: mutating CheckDue HttpOK guard did not flip group-release due: due=%v err=%v", due, err)
		}
	})

	t.Run("mutating ResumeShardMember Decided on !lastDue blocks scan handoff", func(t *testing.T) {
		f := newGCFixture(t)
		a := f.project("demo")
		stubCompaction(t, noCompaction)
		p := gcProject(t, f, "demo")
		card := gcArchivedCard(t, a, "neg-handoff", "")
		name := writeReceipt(t, f.s, "demo", receipt{Key: "neg-notdue", Operation: "move:" + card, Digest: "d", Status: receiptDone, HTTP: 200, CreatedAt: f.clock.now().UTC().Add(-3 * time.Hour)})
		member := intentMember(t, p.root, name, "10h")
		if err := writeReceiptIntent(p.root, receiptIntent{Schema: 1, Receipts: []receiptIntentMember{member}}); err != nil {
			t.Fatal(err)
		}

		prev := serverGCReceiptStepFunc
		serverGCReceiptStepFunc = func(s servergcreceipt.State, e servergcreceipt.Event, pr servergcreceipt.Params) (servergcreceipt.State, bool) {
			next, ok := prev(s, e, pr)
			if ev, isRes := e.(servergcreceipt.ResumeShardMember); isRes && s.DueState == servergcreceipt.DueVerdictNotDue && !ev.LockBusy {
				next.Decided = true
			}
			return next, ok
		}
		defer func() { serverGCReceiptStepFunc = prev }()

		rep, err := f.gc(api.ServerGCRequest{Project: "demo", OlderThan: "1h", LogKeep: 1 << 20})
		if err != nil {
			t.Fatal(err)
		}
		// Because mutated kernel marked Decided=true, scan skipped the receipt so Files==0 and receipt remained on disk!
		if rep.Projects[0].Receipts.Files != 0 || !fileExists(receiptNamePath(p.root, name)) {
			t.Fatalf("negative control failed: mutating ResumeShardMember Decided did not block scan handoff: %+v", rep.Projects[0])
		}
	})
}

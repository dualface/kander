package remote_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

// TestIntegrationSplitClaimPersistenceReplay reproduces the PMQA-001 split
// persistence cut: the server commits ClaimIntegration at generation 1 and
// records its idempotency receipt, then the HTTP response is lost before the
// client persists Claimed=true locally. Restarting with the same OperationID
// must send the identical Idempotency-Key and body, replay generation 1 without
// allocating generation 2, refine every kernel transition, and finish with zero
// residual private refs.
func TestIntegrationSplitClaimPersistenceReplay(t *testing.T) {
	f, _ := movingFixture(t)
	rec := attachRefinementObserver(t, f.a)

	targetClaim := "/" + api.IntegrationID("refs/heads/v2") + "/claim"
	var claimKeys []string
	var claimBodies [][]byte
	f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, targetClaim) {
			body, err := io.ReadAll(r.Body)
			if err != nil {
				t.Errorf("read claim body: %v", err)
				return false
			}
			r.Body = io.NopCloser(bytes.NewReader(body))
			claimKeys = append(claimKeys, r.Header.Get(api.HeaderIdempotencyKey))
			claimBodies = append(claimBodies, body)
			if len(claimKeys) == 1 {
				// Let server commit gen-1 claim, then drop the HTTP response (503).
				sink := &discardResponseWriter{header: make(http.Header)}
				next.ServeHTTP(sink, r)
				w.WriteHeader(http.StatusServiceUnavailable)
				return true
			}
		}
		return false
	}

	options := f.options("split-claim-replay")
	if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
		t.Fatal("dropped claim response must fail first invocation")
	}

	// Verify exact split state: local journal has attempt #1 with claimed=false,
	// while the server ALREADY holds active generation-1 claim.
	attempts := f.attempts(options.OperationID)
	if len(attempts) != 1 {
		t.Fatalf("expected 1 local attempt after lost claim response: %+v", attempts)
	}
	if claimed := readJournalAttemptClaimed(t, f.a, options.OperationID, 0); claimed {
		t.Fatal("expected attempt[0].claimed=false in persisted journal after lost claim response")
	}
	shown, err := f.b.Project.Integration(t.Context(), api.IntegrationID("refs/heads/v2"))
	if err != nil || shown.Generation != 1 || shown.Status != api.ClaimActive || shown.Request.ExecutionID != attempts[0].Request.ExecutionID {
		t.Fatalf("expected server to already hold active gen-1 claim: %+v %v", shown, err)
	}

	// Restart with identical OperationID: must replay exact Idempotency-Key and body.
	result, err := f.a.Integrate(t.Context(), f.first, options)
	if err != nil {
		t.Fatalf("restart after server-committed claim must converge: %v", err)
	}
	if len(claimKeys) != 2 || claimKeys[0] == "" || claimKeys[0] != claimKeys[1] {
		t.Fatalf("expected identical Idempotency-Key across claim replay, got %v", claimKeys)
	}
	if !bytes.Equal(claimBodies[0], claimBodies[1]) {
		t.Fatalf("claim request body changed across replay:\nfirst:  %s\nsecond: %s", claimBodies[0], claimBodies[1])
	}
	if result.Phase != "integrated" || result.Generation != 1 || result.Request.ExecutionID != attempts[0].Request.ExecutionID {
		t.Fatalf("expected gen-1 completion via idempotency replay, got %+v", result)
	}
	if after := f.attempts(options.OperationID); len(after) != 1 {
		t.Fatalf("expected single attempt reused without duplicate attempt: %+v", after)
	}
	if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
		c, ok := tr.Event.(integrationclient.Claim)
		return ok && c.Ok && tr.Before.Attempt == integrationclient.AttemptPhasePrepared && tr.Actual.Attempt == integrationclient.AttemptPhaseClaimed && tr.Accepted
	}) {
		t.Fatal("expected Claim{Ok:true} transitioning Prepared -> Claimed on replay")
	}
	if refs := f.privateRefs(); refs != "" {
		t.Fatalf("residual private auto-merge refs: %s", refs)
	}
	f.complete(result)
}

// TestIntegrationOrphanAutoMergeRefCrashCleanup verifies PMQA-002 and PMQA-006:
//  1. Hard kill (SIGKILL) right after git update-ref and before state.Attempts
//     persistence keeps Schema 1 operation JSON unchanged (no pending_auto_merges
//     field), stores ownership in the per-operation sidecar file that survives a
//     legacy Schema-1 journal rewrite, and deletes the orphan ref on restart.
//  2. Cancellation after git update-ref wrote the ref and before ViaAutoMerge is
//     set still deletes the ref in defer (by registered execution ID).
//  3. When that defer deletion also fails, sidecar ownership is retained until
//     the next restart deletes the orphan ref and converges with zero leaked refs.
func TestIntegrationOrphanAutoMergeRefCrashCleanup(t *testing.T) {
	t.Run("SIGKILL after git update-ref preserves Schema 1 and survives legacy journal rewrite", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)

		var crashedExecID string
		remote.InjectAutoMergeRefCrash(f.a, func(execID string) error {
			crashedExecID = execID
			return errors.New("simulated SIGKILL after git update-ref")
		})

		options := f.options("orphan-automerge-crash")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("simulated hard crash after git update-ref must fail first invocation")
		}
		if crashedExecID == "" {
			t.Fatal("afterAutoMergeRefHook was not invoked")
		}
		// Verify split state: zero persisted attempts, Schema 1 journal has NO
		// pending_auto_merges key, sidecar holds [crashedExecID], and physical ref exists.
		if attempts := f.attempts(options.OperationID); len(attempts) != 0 {
			t.Fatalf("expected zero persisted attempts after pre-commit crash, got %+v", attempts)
		}
		rawJournal, sidecarPath := inspectJournalAndSidecarPath(t, f.a, options.OperationID)
		if strings.Contains(string(rawJournal), "pending_auto_merges") {
			t.Fatalf("Schema 1 operation journal must remain unchanged (found pending_auto_merges): %s", rawJournal)
		}
		if pending := readSidecarPendingAutoMerges(t, sidecarPath); len(pending) != 1 || pending[0] != crashedExecID {
			t.Fatalf("expected sidecar [%s] on disk after simulated SIGKILL, got %v", crashedExecID, pending)
		}
		wantRef := "refs/kander/auto-merge/" + crashedExecID
		if refs := f.privateRefs(); !strings.Contains(refs, wantRef) {
			t.Fatalf("expected orphan private ref %s on disk after simulated SIGKILL, got %q", wantRef, refs)
		}

		// Simulate an older Schema-1 binary reading and rewriting the operation journal
		// (only the original 5 Schema-1 fields): sidecar ownership must remain intact!
		rewriteLegacySchema1Journal(t, f.a, options.OperationID)
		if pending := readSidecarPendingAutoMerges(t, sidecarPath); len(pending) != 1 || pending[0] != crashedExecID {
			t.Fatalf("legacy Schema-1 journal rewrite must not lose sidecar ownership, got %v", pending)
		}

		// Clear crash hook and restart with the same OperationID: orphan ref must be cleaned.
		remote.InjectAutoMergeRefCrash(f.a, nil)
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart after orphan auto-merge ref crash must converge: %v", err)
		}
		if result.Phase != "integrated" || result.Request.ExecutionID == crashedExecID {
			t.Fatalf("unexpected result after restart: %+v (crashed=%s)", result, crashedExecID)
		}
		if _, err := os.Stat(sidecarPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected sidecar file %s removed after restart, got err=%v", sidecarPath, err)
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("orphan or active private ref leaked after restart convergence: %s", refs)
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			_, ok := tr.Event.(integrationclient.CleanupDone)
			return ok && tr.Accepted && tr.Actual.Op == integrationclient.OpPhaseCleaned
		}) {
			t.Fatal("expected CleanupDone on restart convergence")
		}
		f.complete(result)
	})

	t.Run("cancelled after git update-ref wrote ref cleans up in defer before ViaAutoMerge is set", func(t *testing.T) {
		f, _ := movingFixture(t)
		options := f.options("cancel-after-updateref")
		marker := filepath.Join(f.root, "ref-written.marker")
		f.gitWrapper(`case "$*" in *"update-ref refs/kander/auto-merge/"*)
 if [ ! -e "$KANDER_TEST_REF_WRITTEN" ]; then
   "$KANDER_TEST_REAL_GIT" "$@" || exit $?
   : > "$KANDER_TEST_REF_WRITTEN"
   sleep 5
   exit 0
 fi;;
esac
exec "$KANDER_TEST_REAL_GIT" "$@"
`)
		t.Setenv("KANDER_TEST_REF_WRITTEN", marker)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			for range 400 {
				if _, err := os.Stat(marker); err == nil {
					cancel()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()

		if _, err := f.a.Integrate(ctx, f.first, options); err == nil {
			t.Fatal("cancelled git update-ref must fail first invocation")
		}
		// Even though ViaAutoMerge was never set before cancellation, defer deleted
		// the ref by registered execution ID and cleared the sidecar!
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("defer failed to delete ref created before cancel: %s", refs)
		}
		_, sidecarPath := inspectJournalAndSidecarPath(t, f.a, options.OperationID)
		if _, err := os.Stat(sidecarPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected sidecar removed after successful defer cleanup, got err=%v", err)
		}
		// Subsequent restart with healthy context converges cleanly (marker already exists).
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart after cancelled prepare must converge: %v", err)
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs after restart: %s", refs)
		}
		f.complete(result)
	})

	t.Run("cancelled update-ref with failed defer delete retains sidecar until restart cleans it", func(t *testing.T) {
		f, _ := movingFixture(t)
		options := f.options("cancel-and-defer-delete-fails")
		marker := filepath.Join(f.root, "ref-written-2.marker")
		failDelOnce := filepath.Join(f.root, "fail-del-once.flag")
		f.gitWrapper(`case "$*" in
 *"update-ref -d refs/kander/auto-merge/"*)
   if [ ! -e "$KANDER_TEST_FAIL_DEL_ONCE" ]; then : > "$KANDER_TEST_FAIL_DEL_ONCE"; exit 1; fi;;
 *"update-ref refs/kander/auto-merge/"*)
   if [ ! -e "$KANDER_TEST_REF_WRITTEN" ]; then
     "$KANDER_TEST_REAL_GIT" "$@" || exit $?
     : > "$KANDER_TEST_REF_WRITTEN"
     sleep 5
     exit 0
   fi;;
esac
exec "$KANDER_TEST_REAL_GIT" "$@"
`)
		t.Setenv("KANDER_TEST_REF_WRITTEN", marker)
		t.Setenv("KANDER_TEST_FAIL_DEL_ONCE", failDelOnce)

		ctx, cancel := context.WithCancel(t.Context())
		defer cancel()
		go func() {
			for range 400 {
				if _, err := os.Stat(marker); err == nil {
					cancel()
					return
				}
				time.Sleep(10 * time.Millisecond)
			}
		}()

		if _, err := f.a.Integrate(ctx, f.first, options); err == nil {
			t.Fatal("cancelled update-ref + failed defer delete must return error")
		}
		// Because defer delete failed, the ref is still on disk AND the sidecar MUST
		// retain its registered execution ID so restart deletes it.
		if refs := f.privateRefs(); refs == "" {
			t.Fatal("expected ref to remain on disk when defer update-ref -d failed")
		}
		_, sidecarPath := inspectJournalAndSidecarPath(t, f.a, options.OperationID)
		if pending := readSidecarPendingAutoMerges(t, sidecarPath); len(pending) != 1 {
			t.Fatalf("expected sidecar to retain 1 pending execution ID after failed defer delete, got %v", pending)
		}
		// Restart (marker + fail-del-once already exist): sidecar orphan is deleted and integration converges.
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart must clean retained sidecar orphan and converge: %v", err)
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs after restart cleanup: %s", refs)
		}
		if _, err := os.Stat(sidecarPath); !errors.Is(err, os.ErrNotExist) {
			t.Fatalf("expected sidecar removed after restart cleanup, got err=%v", err)
		}
		f.complete(result)
	})
}

// TestIntegrationActionIdempotencyKeyAndBodyReuseOnRetry verifies PMQA-004 and
// PMQA-005 end-to-end across both release and confirm uncertain transport
// retries: identical Idempotency-Key header, byte-identical request body,
// CallId=1 preservation in IntegrationAction, and PendingReleaseRetire guard
// driving active-lease release recovery.
func TestIntegrationActionIdempotencyKeyAndBodyReuseOnRetry(t *testing.T) {
	t.Run("release retry reuses identical Idempotency-Key and body via PendingReleaseRetire", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)

		targetAction := "/" + api.IntegrationID("refs/heads/v2")
		sawPushing := false
		movedInPushing := false
		var relKeys []string
		var relBodies [][]byte
		f.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, targetAction+"/renew") && sawPushing && !movedInPushing {
				movedInPushing = true
				f.foreignPush("move-before-release-key-check.txt")
				return false
			}
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, targetAction) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read action body: %v", err)
					return false
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				var cmd api.IntegrationCommand
				if json.Unmarshal(body, &cmd) == nil {
					switch cmd.Action {
					case "pushing":
						sawPushing = true
					case "release":
						relKeys = append(relKeys, r.Header.Get(api.HeaderIdempotencyKey))
						relBodies = append(relBodies, body)
						if len(relKeys) == 1 {
							w.WriteHeader(http.StatusServiceUnavailable)
							return true
						}
					}
				}
			}
			return false
		}

		options := f.options("release-key-reuse")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("injected 503 on action:release must fail first invocation")
		}
		// Land a merge containing the attempt's ViaCommit onto origin/v2 before
		// restart so PreGitRetire (IsReserved=false), PushingMovedRetire (Contained=true),
		// and AutoMergeRetire (Kept=true) all return None, isolating PendingReleaseRetire.
		first := f.attempts(options.OperationID)[0]
		deliveryGit(t, f.second, "fetch", "-q", "origin")
		deliveryGit(t, f.second, "checkout", "-q", "-B", "carry-push", "origin/v2")
		deliveryGit(t, f.second, "fetch", "-q", f.first, "refs/kander/auto-merge/"+first.Request.ExecutionID)
		deliveryGit(t, f.second, "merge", "-q", "--no-edit", "FETCH_HEAD")
		deliveryGit(t, f.second, "push", "-q", "origin", "HEAD:refs/heads/v2")

		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart must replay staged release and converge: %v", err)
		}
		if len(relKeys) != 2 || relKeys[0] == "" || relKeys[0] != relKeys[1] {
			t.Fatalf("expected identical Idempotency-Key across release retry, got %v", relKeys)
		}
		if !bytes.Equal(relBodies[0], relBodies[1]) {
			t.Fatalf("release body changed across retry:\nfirst:  %s\nsecond: %s", relBodies[0], relBodies[1])
		}
		if !rec.hasGuardEvent(func(tr remote.IntegrationGuardTrace) bool {
			pr, ok := tr.Event.(integrationclientguards.PendingReleaseRetire)
			return ok && pr.Releasing && tr.Next.Retire == integrationclientguards.RetireReasonClaimEnded
		}) {
			t.Fatalf("expected PendingReleaseRetire{Releasing:true} -> RetireReasonClaimEnded guard step, saw %+v", rec.guards)
		}
		if !rec.hasActionEvent(func(tr remote.IntegrationActionTrace) bool {
			_, ok := tr.Event.(integrationaction.SendUncertain)
			return ok && tr.Action == "release" && tr.Before.CallId == 1 && tr.Actual.CallId == 1 && tr.Accepted
		}) {
			t.Fatal("expected SendUncertain on release preserving CallId=1")
		}
		if !rec.hasActionEvent(func(tr remote.IntegrationActionTrace) bool {
			_, ok := tr.Event.(integrationaction.SendSucceeded)
			return ok && tr.Action == "release" && tr.Before.CallId == 1 && tr.Actual.CallId == 1 && tr.Accepted
		}) {
			t.Fatal("expected SendSucceeded on release replay preserving CallId=1")
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})

	t.Run("confirm retry reuses identical Idempotency-Key and body", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)

		targetAction := "/" + api.IntegrationID("refs/heads/v2")
		var confirmKeys []string
		var confirmBodies [][]byte
		f.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, targetAction) {
				body, err := io.ReadAll(r.Body)
				if err != nil {
					t.Errorf("read action body: %v", err)
					return false
				}
				r.Body = io.NopCloser(bytes.NewReader(body))
				var cmd api.IntegrationCommand
				if json.Unmarshal(body, &cmd) == nil && cmd.Action == "confirm" {
					confirmKeys = append(confirmKeys, r.Header.Get(api.HeaderIdempotencyKey))
					confirmBodies = append(confirmBodies, body)
					if len(confirmKeys) == 1 {
						w.WriteHeader(http.StatusServiceUnavailable)
						return true
					}
				}
			}
			return false
		}

		options := f.options("confirm-key-reuse")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("injected 503 on action:confirm must fail first invocation")
		}
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart must replay staged confirm and converge: %v", err)
		}
		if len(confirmKeys) != 2 || confirmKeys[0] == "" || confirmKeys[0] != confirmKeys[1] {
			t.Fatalf("expected identical Idempotency-Key across confirm retry, got %v", confirmKeys)
		}
		if !bytes.Equal(confirmBodies[0], confirmBodies[1]) {
			t.Fatalf("confirm body changed across retry:\nfirst:  %s\nsecond: %s", confirmBodies[0], confirmBodies[1])
		}
		if !rec.hasActionEvent(func(tr remote.IntegrationActionTrace) bool {
			_, ok := tr.Event.(integrationaction.SendUncertain)
			return ok && tr.Action == "confirm" && tr.Before.CallId == 1 && tr.Actual.CallId == 1 && tr.Accepted
		}) {
			t.Fatal("expected SendUncertain on confirm preserving CallId=1")
		}
		if !rec.hasActionEvent(func(tr remote.IntegrationActionTrace) bool {
			_, ok := tr.Event.(integrationaction.SendSucceeded)
			return ok && tr.Action == "confirm" && tr.Before.CallId == 1 && tr.Actual.CallId == 1 && tr.Accepted
		}) {
			t.Fatal("expected SendSucceeded on confirm replay preserving CallId=1")
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})
}

// TestIntegrationPreGitRetireShortCircuitAndReplayAfterAutoMerge covers:
//  1. AC 8: PreGitRetire returning a non-None reason short-circuits BEFORE
//     PushingMovedRetire, AutoMergeRetire, PendingReleaseRetire, and autoMergeKept.
//  2. AC 9: An interrupted auto-merge attempt recovers seamlessly into
//     IntegrationReplayed when the reviewed commits are externally cherry-picked
//     onto the target before restart, retiring the stale auto-merge ref and
//     confirming with zero push and zero residual private refs.
func TestIntegrationPreGitRetireShortCircuitAndReplayAfterAutoMerge(t *testing.T) {
	t.Run("PreGitRetire short-circuits PushingMovedRetire and AutoMergeRetire", func(t *testing.T) {
		f, _ := movingFixture(t)
		f.interruptBeforePush()
		options := f.options("pregit-short-circuit")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("expected push intent interruption")
		}
		firstExec := f.attempts(options.OperationID)[0].Request.ExecutionID
		f.dropIntegrationCredentials()

		// Attach observer only for the restart invocation and record git rev-parse calls.
		rec := attachRefinementObserver(t, f.a)
		logPath := filepath.Join(f.root, "git-rev-parse.log")
		f.gitWrapper(`case "$*" in *"rev-parse --verify --quiet refs/kander/auto-merge/"*)
 echo "$*" >> "$KANDER_TEST_REVPARSE_LOG";;
esac
exec "$KANDER_TEST_REAL_GIT" "$@"
`)
		t.Setenv("KANDER_TEST_REVPARSE_LOG", logPath)

		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart after credential loss must rotate and converge: %v", err)
		}
		// Inspect guard trace from PreGitRetire(identity_changed) until KeepMergeOnRetire:
		// neither PushingMovedRetire, AutoMergeRetire, nor PendingReleaseRetire may run in between.
		rec.mu.Lock()
		guards := append([]remote.IntegrationGuardTrace(nil), rec.guards...)
		rec.mu.Unlock()
		inPreGitWindow := false
		sawPreGit := false
		sawKeepAfterPreGit := false
		for _, g := range guards {
			if _, ok := g.Event.(integrationclientguards.PreGitRetire); ok && g.Next.Retire == integrationclientguards.RetireReasonIdentityChanged {
				inPreGitWindow = true
				sawPreGit = true
				continue
			}
			if inPreGitWindow {
				if _, ok := g.Event.(integrationclientguards.KeepMergeOnRetire); ok {
					sawKeepAfterPreGit = true
					inPreGitWindow = false
					continue
				}
				switch g.Event.(type) {
				case integrationclientguards.PushingMovedRetire,
					integrationclientguards.AutoMergeRetire,
					integrationclientguards.PendingReleaseRetire:
					t.Fatalf("PreGitRetire failed to short-circuit %T before KeepMergeOnRetire", g.Event)
				}
			}
		}
		if !sawPreGit || !sawKeepAfterPreGit {
			t.Fatalf("expected PreGitRetire(identity_changed) -> KeepMergeOnRetire sequence, saw %+v", guards)
		}
		// Verify rev-parse on the first auto-merge ref happened ONLY once (during adoptAutoMerge
		// of attempt #2, NOT during autoMergeKept of attempt #1's PreGitRetire check).
		raw, err := os.ReadFile(logPath)
		if err != nil {
			t.Fatalf("read rev-parse log: %v", err)
		}
		lines := strings.Split(strings.TrimSpace(string(raw)), "\n")
		hits := 0
		for _, line := range lines {
			if strings.Contains(line, firstExec) {
				hits++
			}
		}
		if hits != 1 {
			t.Fatalf("expected exactly 1 rev-parse on %s (adoptAutoMerge only, skipping autoMergeKept), got %d: %q", firstExec, hits, string(raw))
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})

	t.Run("interrupted auto-merge transitions to normalized replay in the same recovery", func(t *testing.T) {
		f, mid := replayFixture(t)
		rec := attachRefinementObserver(t, f.a)

		// Advance target with a non-conflicting foreign commit so attempt #1 must auto-merge.
		f.foreignPush("initial-foreign.txt")
		f.interruptBeforePush()
		options := f.options("automerge-to-replay")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("expected first auto-merge attempt to interrupt before pushing")
		}
		first := f.attempts(options.OperationID)
		if len(first) != 1 || !first[0].Request.ViaAutoMerge {
			t.Fatalf("expected 1 auto-merge attempt before replay transition: %+v", first)
		}
		if refs := f.privateRefs(); refs == "" {
			t.Fatal("expected pinned auto-merge ref before restart")
		}

		// Externally replay the reviewed commits (mid, f.commit) onto origin/v2 before restart.
		_, replayedHead := f.pickOnTarget(mid, f.commit)

		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart must retire stale auto-merge and confirm via replay: %v", err)
		}
		if result.Request.Containment != api.IntegrationReplayed || !result.Request.AlreadyContained || result.Request.ViaAutoMerge {
			t.Fatalf("expected IntegrationReplayed completion, got %+v", result.Request)
		}
		if got := f.targetHead(); got != replayedHead {
			t.Fatalf("replayed recovery must not push to target: got %s want %s", got, replayedHead)
		}
		attempts := f.attempts(options.OperationID)
		if len(attempts) != 2 || !attempts[0].Retired || attempts[0].RetiredFor != "target_moved" || attempts[1].Request.Containment != api.IntegrationReplayed {
			t.Fatalf("expected attempt #1 retired for target_moved and attempt #2 replayed: %+v", attempts)
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			r, ok := tr.Event.(integrationclient.Retire)
			return ok && !r.Carry && r.Moved && tr.Accepted && tr.Actual.MergeRef == integrationclient.MergeRefStateAbsent
		}) {
			t.Fatal("expected Retire{Carry:false, Moved:true} dropping stale auto-merge ref")
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			p, ok := tr.Event.(integrationclient.Prepare)
			return ok && p.Contained && !p.AutoMerge && !p.AdoptCarried && tr.Accepted
		}) {
			t.Fatal("expected Prepare{Contained:true, AutoMerge:false} for replay attempt")
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private auto-merge refs after replay recovery: %s", refs)
		}
		f.complete(result)
	})
}

func readJournalAttemptClaimed(t *testing.T, s *remote.Session, operation string, idx int) bool {
	t.Helper()
	journal, _, err := s.BeginAction("integration", operation)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	var doc struct {
		Attempts []struct {
			Claimed bool `json:"claimed"`
		} `json:"attempts"`
	}
	if err := json.Unmarshal(journal.Value.Result, &doc); err != nil {
		t.Fatal(err)
	}
	return doc.Attempts[idx].Claimed
}

func inspectJournalAndSidecarPath(t *testing.T, s *remote.Session, operation string) ([]byte, string) {
	t.Helper()
	journal, _, err := s.BeginAction("integration", operation)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	return append([]byte(nil), journal.Value.Result...), journal.Path + ".pending-auto-merges"
}

func readSidecarPendingAutoMerges(t *testing.T, sidecarPath string) []string {
	t.Helper()
	data, err := os.ReadFile(sidecarPath)
	if err != nil {
		t.Fatalf("read sidecar %s: %v", sidecarPath, err)
	}
	var ids []string
	if err := json.Unmarshal(data, &ids); err != nil {
		t.Fatalf("decode sidecar %s: %v", sidecarPath, err)
	}
	return ids
}

func rewriteLegacySchema1Journal(t *testing.T, s *remote.Session, operation string) {
	t.Helper()
	journal, _, err := s.BeginAction("integration", operation)
	if err != nil {
		t.Fatal(err)
	}
	defer journal.Close()
	// Exact original 5-field Schema 1 integrationOperation struct (pre-task / ca2f5812).
	var legacy struct {
		Schema   int                       `json:"schema"`
		Options  remote.IntegrationOptions `json:"options"`
		Actor    string                    `json:"actor,omitempty"`
		Attempts []json.RawMessage         `json:"attempts"`
		Result   *api.Integration          `json:"result,omitempty"`
	}
	if err := json.Unmarshal(journal.Value.Result, &legacy); err != nil {
		t.Fatal(err)
	}
	encoded, err := json.Marshal(&legacy)
	if err != nil {
		t.Fatal(err)
	}
	journal.Value.Result = encoded
	if err := journal.Save(); err != nil {
		t.Fatal(err)
	}
}

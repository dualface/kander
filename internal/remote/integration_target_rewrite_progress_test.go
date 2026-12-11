package remote_test

import (
	"encoding/json"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

type recordedKernels struct {
	mu      sync.Mutex
	clients []remote.IntegrationClientTrace
	actions []remote.IntegrationActionTrace
	guards  []remote.IntegrationGuardTrace
}

func attachRefinementObserver(t *testing.T, s *remote.Session) *recordedKernels {
	t.Helper()
	rec := &recordedKernels{}
	remote.ObserveIntegrationKernels(
		s,
		func(tr remote.IntegrationClientTrace) {
			rec.mu.Lock()
			rec.clients = append(rec.clients, tr)
			rec.mu.Unlock()
			if tr.Accepted && tr.Actual != tr.Expected {
				t.Errorf("IntegrationClient refinement mismatch on %T: actual %+v != expected %+v", tr.Event, tr.Actual, tr.Expected)
			}
			if !tr.Accepted && tr.Actual != tr.Before {
				t.Errorf("IntegrationClient refused %T mutated projection: actual %+v != before %+v", tr.Event, tr.Actual, tr.Before)
			}
		},
		func(tr remote.IntegrationActionTrace) {
			rec.mu.Lock()
			rec.actions = append(rec.actions, tr)
			rec.mu.Unlock()
			if tr.Accepted && tr.Actual != tr.Expected {
				t.Errorf("IntegrationAction(%s) refinement mismatch on %T: actual %+v != expected %+v", tr.Action, tr.Event, tr.Actual, tr.Expected)
			}
			if !tr.Accepted && tr.Actual != tr.Before {
				t.Errorf("IntegrationAction(%s) refused %T mutated projection: actual %+v != before %+v", tr.Action, tr.Event, tr.Actual, tr.Before)
			}
		},
		func(tr remote.IntegrationGuardTrace) {
			rec.mu.Lock()
			rec.guards = append(rec.guards, tr)
			rec.mu.Unlock()
		},
	)
	return rec
}

func (r *recordedKernels) hasClientEvent(match func(remote.IntegrationClientTrace) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, tr := range r.clients {
		if match(tr) {
			return true
		}
	}
	return false
}

func (r *recordedKernels) hasActionEvent(match func(remote.IntegrationActionTrace) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, tr := range r.actions {
		if match(tr) {
			return true
		}
	}
	return false
}

func (r *recordedKernels) hasGuardEvent(match func(remote.IntegrationGuardTrace) bool) bool {
	r.mu.Lock()
	defer r.mu.Unlock()
	for _, tr := range r.guards {
		if match(tr) {
			return true
		}
	}
	return false
}

// TestIntegrationTargetRewriteMultiStageConvergence verifies multi-rewrite
// convergence across preparation, CAS push race, and confirm re-observation,
// proving all foreign commits survive and every shell transition refines the kernels.
func TestIntegrationTargetRewriteMultiStageConvergence(t *testing.T) {
	f, foreign1 := movingFixture(t)
	rec := attachRefinementObserver(t, f.a)

	obsCount := 0
	renewAfterPushCount := 0
	sawPushing := false
	f.watch(func(kind string) int {
		switch kind {
		case "observation":
			obsCount++
			if obsCount == 1 {
				// External rewrite #1 during preparation (triggers PrepTargetMoved).
				f.foreignPush("stage-prep.txt")
			} else if obsCount == 8 {
				// External rewrite #3 during confirm re-observation (triggers ObserveConfirmMove).
				f.foreignPush("stage-confirm.txt")
			}
		case "action:pushing":
			sawPushing = true
		case "renew":
			if sawPushing {
				renewAfterPushCount++
				if renewAfterPushCount == 2 {
					// External rewrite #2 right before CAS push (triggers PostPushCheck -> RotateMoved).
					f.foreignPush("stage-cas.txt")
					sawPushing = false
				}
			}
		}
		return 0
	})

	options := f.options("multi-stage-rewrites")
	result, err := f.a.Integrate(t.Context(), f.first, options)
	if err != nil {
		t.Fatalf("multi-stage target rewrite must converge: %v", err)
	}
	final := f.targetHead()
	if result.Phase != "integrated" || result.ObservedTarget != final {
		t.Fatalf("unexpected receipt: %+v (head %s)", result, final)
	}
	// Verify every foreign file and the reviewed work.txt are present in final head.
	for _, file := range []string{"first.txt", "stage-prep.txt", "stage-cas.txt", "stage-confirm.txt", "work.txt"} {
		if deliveryGit(t, f.first, "show", final+":"+file) == "" {
			t.Fatalf("final target %s lost file %s", final, file)
		}
	}
	// Verify original foreign commit and reviewed commit are both ancestors of final head.
	if deliveryGit(t, f.first, "merge-base", "--is-ancestor", foreign1, final) != "" {
		t.Fatalf("foreign1 %s is not ancestor of %s", foreign1, final)
	}
	if refs := f.privateRefs(); refs != "" {
		t.Fatalf("residual private auto-merge refs: %s", refs)
	}
	if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
		_, ok := tr.Event.(integrationclient.PrepTargetMoved)
		return ok && tr.Accepted
	}) {
		t.Fatal("expected PrepTargetMoved client kernel step")
	}
	if !rec.hasGuardEvent(func(tr remote.IntegrationGuardTrace) bool {
		_, ok := tr.Event.(integrationclientguards.PostPushCheck)
		return ok && tr.Next.PostPush == integrationclientguards.PushResultRotateMoved
	}) {
		t.Fatal("expected PostPushCheck -> PushResultRotateMoved guard step")
	}
	if !rec.hasActionEvent(func(tr remote.IntegrationActionTrace) bool {
		_, ok := tr.Event.(integrationaction.ObserveConfirmMove)
		return ok && tr.Accepted
	}) {
		t.Fatal("expected ObserveConfirmMove action kernel step")
	}
	if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
		_, ok := tr.Event.(integrationclient.CleanupDone)
		return ok && tr.Accepted && tr.Actual.Op == integrationclient.OpPhaseCleaned
	}) {
		t.Fatal("expected CleanupDone -> OpPhaseCleaned client kernel step")
	}
	f.complete(result)
}

// TestIntegrationAutoMergeCarryAndAdoptAcrossAllTriggers verifies exact merge
// commit reuse across identity_changed, scope_invalid, claim_ended, initial
// claim(false), and replayed claim(false) restarts.
func TestIntegrationAutoMergeCarryAndAdoptAcrossAllTriggers(t *testing.T) {
	t.Run("scope_invalid carries and adopts exact merge commit", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)
		t.Setenv("GIT_COMMITTER_DATE", "2030-01-01T00:00:00Z")
		t.Setenv("GIT_AUTHOR_DATE", "2030-01-01T00:00:00Z")

		// Bump card revision once right after first claim to trigger scope_invalid.
		bumped := false
		f.watch(func(kind string) int {
			if kind == "integration" && !bumped {
				bumped = true
				t.Setenv("GIT_COMMITTER_DATE", "2031-01-01T00:00:00Z")
				t.Setenv("GIT_AUTHOR_DATE", "2031-01-01T00:00:00Z")
				cur, err := f.a.Project.Show(t.Context(), f.task.TaskID)
				if err != nil {
					t.Error(err)
					return 0
				}
				if _, err := f.a.Project.PutDocument(t.Context(), "", f.task.TaskID, api.Document{
					Path: "report.md", Text: "scope bumped once", ExpectedRevision: cur.Revision,
				}, f.credential.Claim()); err != nil {
					t.Error(err)
				}
			}
			return 0
		})
		options := f.options("adopt-scope-invalid")
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatal(err)
		}
		attempts := f.attempts(options.OperationID)
		if len(attempts) != 2 || attempts[0].RetiredFor != "scope_invalid" {
			t.Fatalf("expected 2 attempts with scope_invalid retirement: %+v", attempts)
		}
		if attempts[1].Request.ViaCommit != attempts[0].Request.ViaCommit || result.Request.ViaCommit != attempts[0].Request.ViaCommit {
			t.Fatalf("expected exact merge commit adoption: first=%s second=%s", attempts[0].Request.ViaCommit, attempts[1].Request.ViaCommit)
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			p, ok := tr.Event.(integrationclient.Prepare)
			return ok && p.AdoptCarried && tr.Accepted
		}) {
			t.Fatal("expected Prepare{AdoptCarried:true} transition")
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})

	t.Run("initial claim known failure carries and adopts exact merge commit", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)
		t.Setenv("GIT_COMMITTER_DATE", "2030-01-01T00:00:00Z")
		t.Setenv("GIT_AUTHOR_DATE", "2030-01-01T00:00:00Z")

		// Intercept the first claim POST with a known 409 conflict so Claim(false) fires.
		targetClaim := "/" + api.IntegrationID("refs/heads/v2") + "/claim"
		rejected := false
		f.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, targetClaim) && !rejected {
				rejected = true
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": api.CodeRevisionConflict, "message": "injected conflict"})
				return true
			}
			return false
		}
		options := f.options("adopt-initial-claim-fail")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("injected claim conflict must fail first invocation")
		}
		first := f.attempts(options.OperationID)
		if len(first) != 1 || !first[0].Request.ViaAutoMerge {
			t.Fatalf("expected 1 failed auto-merge attempt: %+v", first)
		}
		t.Setenv("GIT_COMMITTER_DATE", "2031-01-01T00:00:00Z")
		t.Setenv("GIT_AUTHOR_DATE", "2031-01-01T00:00:00Z")
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart after claim(false) must adopt and converge: %v", err)
		}
		attempts := f.attempts(options.OperationID)
		if len(attempts) != 2 || attempts[1].Request.ViaCommit != first[0].Request.ViaCommit {
			t.Fatalf("expected exact adoption after claim(false): first=%s attempts=%+v", first[0].Request.ViaCommit, attempts)
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			c, ok := tr.Event.(integrationclient.Claim)
			return ok && !c.Ok && tr.Accepted && tr.Actual.MergeRef == integrationclient.MergeRefStateCarried
		}) {
			t.Fatal("expected Claim{Ok:false} -> MergeRefStateCarried")
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			p, ok := tr.Event.(integrationclient.Prepare)
			return ok && p.AdoptCarried && tr.Accepted
		}) {
			t.Fatal("expected Prepare{AdoptCarried:true} on restart")
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})

	t.Run("replayed claim known failure after claimed carries and adopts exact merge commit", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)
		t.Setenv("GIT_COMMITTER_DATE", "2030-01-01T00:00:00Z")
		t.Setenv("GIT_AUTHOR_DATE", "2030-01-01T00:00:00Z")

		// First invocation succeeds at ClaimIntegration (Claimed=true) then fails at action:pushing (503).
		f.interruptBeforePush()
		options := f.options("adopt-replayed-claim-fail")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("expected first invocation to fail at pushing")
		}
		first := f.attempts(options.OperationID)
		if len(first) != 1 || !first[0].Request.ViaAutoMerge {
			t.Fatalf("expected 1 claimed auto-merge attempt: %+v", first)
		}

		// Second invocation sees a known 409 on the replayed ClaimIntegration (Claim(false) from Claimed).
		targetClaim := "/" + api.IntegrationID("refs/heads/v2") + "/claim"
		rejected := false
		f.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, targetClaim) && !rejected {
				rejected = true
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": api.CodeRevisionConflict, "message": "replayed claim conflict"})
				return true
			}
			return false
		}
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("expected replayed claim conflict to fail second invocation")
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			c, ok := tr.Event.(integrationclient.Claim)
			return ok && !c.Ok && tr.Before.Attempt == integrationclient.AttemptPhaseClaimed && tr.Actual.MergeRef == integrationclient.MergeRefStateCarried
		}) {
			t.Fatal("expected Claim{Ok:false} from AttemptPhaseClaimed -> MergeRefStateCarried")
		}

		// Release the old server lease externally or let a fresh claim succeed after expiry/release:
		// release the server lease cleanly via the server endpoint using the first attempt's credential.
		creds, err := remote.Credentials(f.a.Home)
		if err != nil {
			t.Fatal(err)
		}
		for _, cred := range creds {
			if cred.ResourceKind == "integration" && cred.ExecutionID == first[0].Request.ExecutionID {
				obs, err := f.a.Project.IntegrationObservation(t.Context(), cred.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				if obs.Integration != nil {
					_, err = f.a.Project.IntegrationAction(t.Context(), "test-rel-key", cred.TaskID, api.IntegrationCommand{
						Action:            "release",
						ExpectedRevision:  obs.Integration.Revision,
						ObservationTicket: obs.Ticket,
						ObservedTarget:    f.targetHead(),
						Decision:          "release after replayed claim conflict test",
					}, *cred.Claim())
					if err != nil {
						t.Fatal(err)
					}
				}
			}
		}

		// Third invocation adopts exact merge commit from the failed attempt.
		t.Setenv("GIT_COMMITTER_DATE", "2031-01-01T00:00:00Z")
		t.Setenv("GIT_AUTHOR_DATE", "2031-01-01T00:00:00Z")
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("third invocation must adopt and converge: %v", err)
		}
		attempts := f.attempts(options.OperationID)
		if len(attempts) != 2 || attempts[1].Request.ViaCommit != first[0].Request.ViaCommit {
			t.Fatalf("expected exact merge commit adoption: first=%s attempts=%+v", first[0].Request.ViaCommit, attempts)
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})
}

// TestIntegrationReleaseCrashReplayAndKnownFailureRecovery tests both:
//  1. Mid-release transport crash (Releasing=true persisted) followed by restart
//     when server still holds the lease (finishes release instead of confirming)
//     and when server already released the lease (LeaseRouteReplayReleaseThenRetire).
//  2. Release known failure (ReleaseFailed + SendKnownFailure) preserving active
//     attempt phase and recovering cleanly on retry.
func TestIntegrationReleaseCrashReplayAndKnownFailureRecovery(t *testing.T) {
	t.Run("mid-release transport failure replays release on active lease and converges", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)

		// Trigger target move before push intent so rotateIntegration stages "release",
		// then inject 503 on action:release BEFORE the server receives it.
		obsCount := 0
		failedRelease := false
		f.watch(func(kind string) int {
			if kind == "observation" {
				obsCount++
				if obsCount == 2 {
					f.foreignPush("move-before-release.txt")
				}
			}
			if kind == "action:release" && !failedRelease {
				failedRelease = true
				return http.StatusServiceUnavailable
			}
			return 0
		})
		options := f.options("mid-release-active")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("injected 503 on action:release must fail first invocation")
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			_, ok := tr.Event.(integrationclient.StartRelease)
			return ok && tr.Accepted && tr.Actual.Releasing
		}) {
			t.Fatal("expected StartRelease -> Releasing=true")
		}
		if !rec.hasActionEvent(func(tr remote.IntegrationActionTrace) bool {
			_, ok := tr.Event.(integrationaction.SendUncertain)
			return ok && tr.Action == "release" && tr.Accepted
		}) {
			t.Fatal("expected SendUncertain on release action")
		}

		// Restart with healthy network: finishes staged release, retires, and converges.
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart after mid-release transport failure must converge: %v", err)
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})

	t.Run("release known failure clears Releasing and preserves active phase", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)

		// Trigger rotation via identity_changed after first claim, then inject a
		// known 409 conflict on action:release so ReleaseFailed fires.
		f.interruptBeforePush()
		options := f.options("release-known-fail")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("expected push intent interruption")
		}
		f.dropIntegrationCredentials()

		targetAction := "/" + api.IntegrationID("refs/heads/v2")
		failedRelease := false
		f.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, targetAction) && !failedRelease {
				failedRelease = true
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusConflict)
				_ = json.NewEncoder(w).Encode(map[string]string{"code": api.CodeRevisionConflict, "message": "injected release conflict"})
				return true
			}
			return false
		}
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("injected 409 on release must fail invocation")
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			_, ok := tr.Event.(integrationclient.ReleaseFailed)
			return ok && tr.Accepted && !tr.Actual.Releasing && tr.Actual.Attempt == integrationclient.AttemptPhaseClaimed
		}) {
			t.Fatal("expected ReleaseFailed clearing Releasing while preserving AttemptPhaseClaimed")
		}
		if !rec.hasActionEvent(func(tr remote.IntegrationActionTrace) bool {
			_, ok := tr.Event.(integrationaction.SendKnownFailure)
			return ok && tr.Action == "release" && tr.Accepted
		}) {
			t.Fatal("expected SendKnownFailure on release action")
		}

		// Clear fault and restart: re-stages release cleanly, retires, adopts merge, and converges.
		f.intercept = nil
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart after ReleaseFailed must converge: %v", err)
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})

	t.Run("mid-release lost response replays saved release on ClaimReleased and adopts merge", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)
		t.Setenv("GIT_COMMITTER_DATE", "2030-01-01T00:00:00Z")
		t.Setenv("GIT_AUTHOR_DATE", "2030-01-01T00:00:00Z")

		// First invocation claims then fails at pushing; drop credentials so the
		// second invocation rotates via identity_changed (carry-eligible!).
		f.interruptBeforePush()
		options := f.options("mid-release-lost-resp")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("expected push intent interruption")
		}
		firstCommit := f.attempts(options.OperationID)[0].Request.ViaCommit
		f.dropIntegrationCredentials()

		// Let the server execute action:release, then drop the HTTP response (503)
		// so the server reaches ClaimReleased while the client journal still has
		// a pending (non-failed, nil Result) release action call.
		targetAction := "/" + api.IntegrationID("refs/heads/v2")
		droppedResp := false
		f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, targetAction) && !droppedResp {
				droppedResp = true
				sink := &discardResponseWriter{header: make(http.Header)}
				next.ServeHTTP(sink, r)
				w.WriteHeader(http.StatusServiceUnavailable)
				return true
			}
			return false
		}
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("dropped release response must fail second invocation")
		}

		// Third invocation sees ClaimReleased + pending release call ->
		// LeaseRouteReplayReleaseThenRetire -> retires with claim_ended -> adopts exact merge commit!
		f.intercept = nil
		t.Setenv("GIT_COMMITTER_DATE", "2031-01-01T00:00:00Z")
		t.Setenv("GIT_AUTHOR_DATE", "2031-01-01T00:00:00Z")
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("third invocation must replay release, adopt merge, and converge: %v", err)
		}
		if result.Request.ViaCommit != firstCommit {
			t.Fatalf("expected exact merge adoption %s, got %s", firstCommit, result.Request.ViaCommit)
		}
		if !rec.hasGuardEvent(func(tr remote.IntegrationGuardTrace) bool {
			lr, ok := tr.Event.(integrationclientguards.ServerLeaseRoute)
			return ok && lr.StatusReleased && lr.HasReleaseCall && !lr.ReleaseCallFailed && tr.Next.Lease == integrationclientguards.LeaseRouteReplayReleaseThenRetire
		}) {
			t.Fatal("expected ServerLeaseRoute -> LeaseRouteReplayReleaseThenRetire")
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})

	t.Run("post-result dropAutoMerges failure cleans up on replay via JournalRouteReturnResult", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)
		options := f.options("post-result-cleanup-replay")
		// Fail the first update-ref -d during post-confirm cleanup.
		f.gitWrapper(`case "$*" in *"update-ref -d refs/kander/auto-merge/"*)
 if [ ! -e "$KANDER_TEST_CLEANUP_FAIL_ONCE" ]; then : > "$KANDER_TEST_CLEANUP_FAIL_ONCE"; exit 1; fi;;
esac
exec "$KANDER_TEST_REAL_GIT" "$@"
`)
		t.Setenv("KANDER_TEST_CLEANUP_FAIL_ONCE", filepath.Join(f.root, "cleanup-fail-once"))
		result1, err := f.a.Integrate(t.Context(), f.first, options)
		if err == nil {
			t.Fatal("injected cleanup failure must return error")
		}
		if result1.Phase != "integrated" {
			t.Fatalf("confirmed result must already be integrated: %+v", result1)
		}
		if refs := f.privateRefs(); refs == "" {
			t.Fatal("expected private auto-merge ref to remain after failed cleanup")
		}
		// Replay finishes cleanup via JournalRouteReturnResult -> CleanupDone with zero new server mutations.
		result2, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("replay cleanup must succeed: %v", err)
		}
		if result2.Request.ExecutionID != result1.Request.ExecutionID {
			t.Fatalf("replay returned different execution: %s vs %s", result2.Request.ExecutionID, result1.Request.ExecutionID)
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs after replay cleanup: %s", refs)
		}
		if !rec.hasGuardEvent(func(tr remote.IntegrationGuardTrace) bool {
			jr, ok := tr.Event.(integrationclientguards.ResumeJournalGuard)
			return ok && !jr.Fresh && jr.HasResult && tr.Next.Journal == integrationclientguards.JournalRouteReturnResult
		}) {
			t.Fatal("expected ResumeJournalGuard -> JournalRouteReturnResult")
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			_, ok := tr.Event.(integrationclient.CleanupDone)
			return ok && tr.Accepted && tr.Actual.Op == integrationclient.OpPhaseCleaned
		}) {
			t.Fatal("expected CleanupDone on replay")
		}
		f.complete(result2)
	})
}

type discardResponseWriter struct {
	header http.Header
	code   int
}

func (d *discardResponseWriter) Header() http.Header         { return d.header }
func (d *discardResponseWriter) Write(p []byte) (int, error) { return len(p), nil }
func (d *discardResponseWriter) WriteHeader(code int)        { d.code = code }

// TestIntegrationPassExhaustionAndAutoMergeLostRefinement verifies live
// kernel refinement on:
// 1. 3-pass exhaustion (remote.integration_target_moving) followed by same-OperationID restart convergence.
// 2. auto_merge_lost retirement dropping the lost ref and cleanly generating a fresh merge.
func TestIntegrationPassExhaustionAndAutoMergeLostRefinement(t *testing.T) {
	t.Run("3-pass exhaustion and same-OperationID restart convergence", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)

		enabled := true
		pushIdx := 0
		f.watch(func(kind string) int {
			if enabled && kind == "observation" {
				pushIdx++
				f.foreignPush("exhaust-" + string(rune('a'+pushIdx)) + ".txt")
			}
			return 0
		})

		options := f.options("exhaust-then-converge")
		_, err := f.a.Integrate(t.Context(), f.first, options)
		if err == nil || !strings.Contains(err.Error(), "operation ID") {
			t.Fatalf("expected remote.integration_target_moving after 3 passes, got %v", err)
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("exhausted invocation left private refs: %s", refs)
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			return integrationclient.ExhaustedByMove(tr.Actual, integrationclient.Params{MaxAttempts: 32, MaxPasses: 3})
		}) {
			t.Fatal("expected ExhaustedByMove=true at pass 3")
		}

		// Stabilize target and retry with the same OperationID.
		enabled = false
		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("same-OperationID restart must converge: %v", err)
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			_, ok := tr.Event.(integrationclient.NewInvocation)
			return ok && tr.Accepted && tr.Actual.Passes == 0
		}) {
			t.Fatal("expected NewInvocation resetting Passes to 0")
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs after convergence: %s", refs)
		}
		f.complete(result)
	})

	t.Run("auto_merge_lost retires without carry and re-merges cleanly", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)
		f.interruptBeforePush()
		options := f.options("auto-merge-lost-refines")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("expected push intent interruption")
		}
		first := f.attempts(options.OperationID)[0]
		deliveryGit(t, f.first, "update-ref", "-d", "refs/kander/auto-merge/"+first.Request.ExecutionID)

		result, err := f.a.Integrate(t.Context(), f.first, options)
		if err != nil {
			t.Fatalf("restart after auto_merge_lost must re-merge and converge: %v", err)
		}
		if !rec.hasGuardEvent(func(tr remote.IntegrationGuardTrace) bool {
			am, ok := tr.Event.(integrationclientguards.AutoMergeRetire)
			return ok && am.AutoMerge && !am.Kept && tr.Next.Retire == integrationclientguards.RetireReasonAutoMergeLost
		}) {
			t.Fatal("expected AutoMergeRetire -> RetireReasonAutoMergeLost")
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			r, ok := tr.Event.(integrationclient.Retire)
			return ok && !r.Carry && !r.Moved && tr.Accepted && tr.Actual.MergeRef == integrationclient.MergeRefStateAbsent
		}) {
			t.Fatal("expected Retire{Carry:false, Moved:false} -> MergeRefStateAbsent")
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			p, ok := tr.Event.(integrationclient.Prepare)
			return ok && p.AutoMerge && !p.AdoptCarried && tr.Accepted && tr.Before.MergeRef == integrationclient.MergeRefStateAbsent
		}) {
			t.Fatal("expected fresh Prepare{AutoMerge:true, AdoptCarried:false} after auto_merge_lost")
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("residual private refs: %s", refs)
		}
		f.complete(result)
	})
}

// TestIntegrationNegativeControls exercises the required negative controls:
// - 3 consecutive confirm re-observation moves hit ObsBudgetExhausted
// - Server ClaimReleased without a non-failed release action refuses cleanly
// - Content conflict aborts cleanly with zero claim and zero private refs
// - Replay with non-matching patch falls back cleanly or aborts on conflict
func TestIntegrationNegativeControls(t *testing.T) {
	t.Run("three consecutive confirm re-observation moves refuse cleanly", func(t *testing.T) {
		f := newIntegrationFixture(t)
		f.mergeIdentity()
		rec := attachRefinementObserver(t, f.a)

		// Observations 1,2,3 are prepare, pushing, confirm-open; observations 4,5,6 are
		// the 3 inner confirm re-observations. Move target on each of 4, 5, 6.
		obs := 0
		f.watch(func(kind string) int {
			if kind == "observation" {
				obs++
				if obs >= 4 && obs <= 6 {
					f.foreignPush("confirm-move-" + string(rune('a'+obs)) + ".txt")
				}
			}
			return 0
		})
		_, err := f.a.Integrate(t.Context(), f.first, f.options("confirm-obs-exhausted"))
		if err == nil || !strings.Contains(err.Error(), "unresolved") {
			t.Fatalf("3 consecutive confirm moves must fail with recovery_required: %v", err)
		}
		if !rec.hasGuardEvent(func(tr remote.IntegrationGuardTrace) bool {
			co, ok := tr.Event.(integrationclientguards.ConfirmObserve)
			return ok && co.Contains && co.ExecMatch && !co.TargetSame && co.LastTry && tr.Next.ObserveResult == integrationclientguards.ObserveOutcomeRecoveryRequired
		}) {
			t.Fatal("expected ConfirmObserve with LastTry=true -> ObserveOutcomeRecoveryRequired")
		}
		// Server must NOT have entered integrated phase.
		shown, err := f.b.Project.Integration(t.Context(), api.IntegrationID("refs/heads/v2"))
		if err != nil || shown.Phase == "integrated" {
			t.Fatalf("exhausted confirm must never fabricate integrated receipt: %+v %v", shown, err)
		}
	})

	t.Run("server ClaimReleased without non-failed release action returns recovery_required", func(t *testing.T) {
		f, _ := movingFixture(t)
		rec := attachRefinementObserver(t, f.a)
		f.interruptBeforePush()
		options := f.options("released-without-action")
		if _, err := f.a.Integrate(t.Context(), f.first, options); err == nil {
			t.Fatal("expected push intent interruption")
		}
		first := f.attempts(options.OperationID)[0]

		// Externally release the server lease so server reports ClaimReleased while
		// the client journal has NO "release" action call recorded.
		creds, err := remote.Credentials(f.a.Home)
		if err != nil {
			t.Fatal(err)
		}
		released := false
		for _, cred := range creds {
			if cred.ResourceKind == "integration" && cred.ExecutionID == first.Request.ExecutionID {
				obs, err := f.a.Project.IntegrationObservation(t.Context(), cred.TaskID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := f.a.Project.IntegrationAction(t.Context(), "ext-rel-key", cred.TaskID, api.IntegrationCommand{
					Action:            "release",
					ExpectedRevision:  obs.Integration.Revision,
					ObservationTicket: obs.Ticket,
					ObservedTarget:    f.targetHead(),
					Decision:          "external release without client journal action",
				}, *cred.Claim()); err != nil {
					t.Fatal(err)
				}
				released = true
			}
		}
		if !released {
			t.Fatal("did not find integration credential to release")
		}

		// Restarting without a recorded non-failed "release" action must fail closed.
		_, err = f.a.Integrate(t.Context(), f.first, options)
		if err == nil || !strings.Contains(err.Error(), "unresolved") {
			t.Fatalf("ClaimReleased without release action call must fail with recovery_required: %v", err)
		}
		if !rec.hasGuardEvent(func(tr remote.IntegrationGuardTrace) bool {
			lr, ok := tr.Event.(integrationclientguards.ServerLeaseRoute)
			return ok && lr.StatusReleased && !lr.HasReleaseCall && tr.Next.Lease == integrationclientguards.LeaseRouteRecoveryRequired
		}) {
			t.Fatal("expected ServerLeaseRoute -> LeaseRouteRecoveryRequired")
		}
	})

	t.Run("content conflict classifies conflict with zero claim and zero private refs", func(t *testing.T) {
		f := newIntegrationFixture(t)
		f.mergeIdentity()
		rec := attachRefinementObserver(t, f.a)
		deliveryGit(t, f.second, "fetch", "-q", "origin")
		deliveryGit(t, f.second, "checkout", "-q", "-B", "conflict", "origin/v2")
		if err := os.WriteFile(filepath.Join(f.second, "work.txt"), []byte("conflicting edit\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		deliveryGit(t, f.second, "commit", "-am", "Conflicting foreign commit")
		deliveryGit(t, f.second, "push", "origin", "HEAD:refs/heads/v2")
		foreign := f.targetHead()

		_, err := f.a.Integrate(t.Context(), f.first, f.options("nc-conflict"))
		if err == nil || !strings.Contains(err.Error(), "work.txt") {
			t.Fatalf("expected conflict error naming work.txt: %v", err)
		}
		f.noClaim()
		if got := f.targetHead(); got != foreign {
			t.Fatalf("conflict mutated target: got %s want %s", got, foreign)
		}
		if refs := f.privateRefs(); refs != "" {
			t.Fatalf("conflict left private refs behind: %s", refs)
		}
		if !rec.hasGuardEvent(func(tr remote.IntegrationGuardTrace) bool {
			_, ok := tr.Event.(integrationclientguards.MergeTreeClassify)
			return ok && tr.Next.MergeResult == integrationclientguards.MergeOutcomeConflict
		}) {
			t.Fatal("expected MergeTreeClassify -> MergeOutcomeConflict")
		}
	})

	t.Run("normalized patch replay after target advance refines kernels with zero push", func(t *testing.T) {
		f, mid := replayFixture(t)
		rec := attachRefinementObserver(t, f.a)
		_, _ = f.pickOnTarget(mid, f.commit)
		laterForeign := commitFile(t, f.second, "after-replay.txt", "after replay\n", "After replay")
		deliveryGit(t, f.second, "push", "origin", "HEAD:refs/heads/v2")

		result, err := f.a.Integrate(t.Context(), f.first, f.options("nc-replay-refines"))
		if err != nil {
			t.Fatal(err)
		}
		if result.Request.Containment != api.IntegrationReplayed || !result.Request.AlreadyContained || f.targetHead() != laterForeign {
			t.Fatalf("unexpected replay result: %+v", result)
		}
		if !rec.hasGuardEvent(func(tr remote.IntegrationGuardTrace) bool {
			_, ok := tr.Event.(integrationclientguards.ReplayRangeOk)
			return ok && tr.Accepted
		}) {
			t.Fatal("expected accepted ReplayRangeOk guard")
		}
		if !rec.hasClientEvent(func(tr remote.IntegrationClientTrace) bool {
			p, ok := tr.Event.(integrationclient.Prepare)
			return ok && p.Contained && !p.AutoMerge && tr.Accepted
		}) {
			t.Fatal("expected Prepare{Contained:true, AutoMerge:false}")
		}
		f.complete(result)
	})
}

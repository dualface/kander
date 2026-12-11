package remote

import (
	"context"
	"errors"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
)

func runTestGit(t *testing.T, dir string, args ...string) string {
	t.Helper()
	cmd := exec.CommandContext(t.Context(), "git", append([]string{"-C", dir}, args...)...)
	cmd.Env = append(os.Environ(),
		"GIT_CONFIG_NOSYSTEM=1",
		"GIT_AUTHOR_NAME=Kernel Test",
		"GIT_AUTHOR_EMAIL=kernel@example.invalid",
		"GIT_COMMITTER_NAME=Kernel Test",
		"GIT_COMMITTER_EMAIL=kernel@example.invalid",
	)
	out, err := cmd.CombinedOutput()
	if err != nil {
		t.Fatalf("git %v: %s (%v)", args, out, err)
	}
	return strings.TrimSpace(string(out))
}

// TestIntegrationClientProjectionRefinesEveryKernelEvent checks that the
// three-source Go projection matches integrationclient.Step on every accepted
// transition and stays unchanged on refused transitions.
func TestIntegrationClientProjectionRefinesEveryKernelEvent(t *testing.T) {
	var seen []IntegrationClientTrace
	sess := &Session{}
	ObserveIntegrationKernels(sess, func(tr IntegrationClientTrace) {
		seen = append(seen, tr)
		if tr.Accepted && tr.Actual != tr.Expected {
			t.Errorf("accepted event %T diverged: actual %+v != expected %+v", tr.Event, tr.Actual, tr.Expected)
		}
		if !tr.Accepted && tr.Actual != tr.Before {
			t.Errorf("refused event %T mutated state: actual %+v != before %+v", tr.Event, tr.Actual, tr.Before)
		}
	}, nil, nil)

	state := &integrationOperation{Schema: 1}
	tr := &integrationClientTracker{}

	if got := projectIntegrationClientState(state, tr); got != integrationclient.Initial(integrationClientParams) {
		t.Fatalf("initial projection %+v != kernel initial", got)
	}

	// Negative control: contained && autoMerge is refused without mutating projection.
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.Prepare{Contained: true, AutoMerge: true}, nil); ok {
		t.Fatal("Prepare(contained=true, autoMerge=true) must be refused")
	}
	// Negative control: adoptCarried without a carried ref is refused.
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.Prepare{AutoMerge: true, AdoptCarried: true}, nil); ok {
		t.Fatal("Prepare(adoptCarried=true) without carried merge must be refused")
	}

	// PrepTargetMoved increments passes and sets lastMoved.
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.PrepTargetMoved{}, func() {
		tr.passes++
		tr.lastMoved = true
		tr.carriedCleared = true
	}); !ok {
		t.Fatal("PrepTargetMoved must succeed")
	}

	// Prepare autoMerge attempt #1.
	a1 := &integrationAttempt{
		Request: api.IntegrationRequest{ExecutionID: "exec-1", ViaAutoMerge: true, ViaCommit: strings.Repeat("a", 40)},
		Actions: map[string]*integrationActionCall{},
	}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.Prepare{AutoMerge: true}, func() {
		state.Attempts = append(state.Attempts, a1)
		tr.carriedCleared = false
		tr.lastMoved = false
		tr.serverPushing = false
	}); !ok {
		t.Fatal("Prepare auto-merge attempt must succeed")
	}

	// ClaimRefresh(true) keeps prepared phase and latches refreshed.
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.ClaimRefresh{Ok: true}, func() {
		tr.refreshed = true
	}); !ok {
		t.Fatal("ClaimRefresh(true) must succeed")
	}
	// Second ClaimRefresh in same invocation is refused.
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.ClaimRefresh{Ok: true}, nil); ok {
		t.Fatal("second ClaimRefresh in same invocation must be refused")
	}

	// Claim(false) transitions prepared auto-merge attempt to failed + carried.
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.Claim{Ok: false}, func() {
		a1.Failed = true
		tr.carriedCleared = false
	}); !ok {
		t.Fatal("Claim(false) must succeed")
	}
	if !integrationclient.HasCarriedMerge(projectIntegrationClientState(state, tr), integrationClientParams) {
		t.Fatal("failed auto-merge attempt must project HasCarriedMerge=true")
	}

	// NewInvocation resets transient pass/refreshed/lastMoved counters while keeping carried merge.
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.NewInvocation{}, func() {
		tr.passes = 0
		tr.refreshed = false
		tr.lastMoved = false
	}); !ok {
		t.Fatal("NewInvocation must succeed")
	}

	// Prepare adopting the carried merge.
	a2 := &integrationAttempt{
		Request: api.IntegrationRequest{ExecutionID: "exec-2", ViaAutoMerge: true, ViaCommit: strings.Repeat("a", 40)},
		Actions: map[string]*integrationActionCall{},
	}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.Prepare{AutoMerge: true, AdoptCarried: true}, func() {
		state.Attempts = append(state.Attempts, a2)
		tr.carriedCleared = false
		tr.lastMoved = false
	}); !ok {
		t.Fatal("Prepare(adoptCarried=true) from carried merge must succeed")
	}

	// Claim(true) -> EnterPushing -> StartRelease -> ReleaseFailed -> StartRelease -> Retire(carry=true).
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.Claim{Ok: true}, func() {
		a2.Claimed = true
	}); !ok {
		t.Fatal("Claim(true) must succeed")
	}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.EnterPushing{}, func() {
		tr.serverPushing = true
	}); !ok {
		t.Fatal("EnterPushing must succeed")
	}
	relCall := &integrationActionCall{Key: "rel-1"}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.StartRelease{}, func() {
		a2.Actions["release"] = relCall
	}); !ok {
		t.Fatal("StartRelease must succeed")
	}
	// Negative control: ConfirmOk while releasing=true must be refused.
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.ConfirmOk{}, nil); ok {
		t.Fatal("ConfirmOk while releasing=true must be refused")
	}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.ReleaseFailed{}, func() {
		relCall.Failed = true
	}); !ok {
		t.Fatal("ReleaseFailed must succeed")
	}
	// ReleaseFailed preserves AttemptPhasePushing and clears Releasing.
	if got := projectIntegrationClientState(state, tr); got.Attempt != integrationclient.AttemptPhasePushing || got.Releasing {
		t.Fatalf("after ReleaseFailed: got %+v", got)
	}
	a2.Actions["release"] = &integrationActionCall{Key: "rel-2"}
	// Reset first so before reflects Releasing=false before stepping StartRelease.
	a2.Actions["release"].Failed = true
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.StartRelease{}, func() {
		a2.Actions["release"] = &integrationActionCall{Key: "rel-2"}
	}); !ok {
		t.Fatal("re-staged StartRelease must succeed")
	}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.Retire{Carry: true, Moved: false}, func() {
		a2.Retired, a2.RetiredFor = true, retireClaimEnded
		tr.passes++
		tr.lastMoved = false
		tr.carriedCleared = false
		tr.serverPushing = false
	}); !ok {
		t.Fatal("Retire(carry=true) must succeed")
	}

	// Attempt #3: contained=true, Claim(true) -> ConfirmOk directly (no EnterPushing) -> CleanupDone.
	a3 := &integrationAttempt{
		Request: api.IntegrationRequest{ExecutionID: "exec-3", AlreadyContained: true},
		Actions: map[string]*integrationActionCall{},
	}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.Prepare{Contained: true}, func() {
		state.Attempts = append(state.Attempts, a3)
		tr.carriedCleared = false
		tr.lastMoved = false
		tr.serverPushing = false
	}); !ok {
		t.Fatal("Prepare(contained=true) must succeed")
	}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.Claim{Ok: true}, func() {
		a3.Claimed = true
	}); !ok {
		t.Fatal("Claim(true) on contained attempt must succeed")
	}
	// Negative control: EnterPushing on contained attempt must be refused.
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.EnterPushing{}, nil); ok {
		t.Fatal("EnterPushing on contained attempt must be refused")
	}
	res := api.Integration{ID: "refs/heads/v2", Phase: "integrated"}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.ConfirmOk{}, func() {
		state.Result = &res
	}); !ok {
		t.Fatal("ConfirmOk on contained claimed attempt must succeed")
	}
	if !integrationclient.IsComplete(projectIntegrationClientState(state, tr), integrationClientParams) {
		t.Fatal("finished op must satisfy IsComplete")
	}
	if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.CleanupDone{}, func() {
		tr.cleaned = true
	}); !ok {
		t.Fatal("CleanupDone must succeed")
	}
	if got := projectIntegrationClientState(state, tr); got.Op != integrationclient.OpPhaseCleaned || got.MergeRef != integrationclient.MergeRefStateAbsent {
		t.Fatalf("after CleanupDone: got %+v", got)
	}
	if len(seen) < 16 {
		t.Fatalf("expected at least 16 observed client steps, got %d", len(seen))
	}
}

// TestIntegrationClientRecoverIntegratedAndPassExhaustionQueries verifies
// RecoverIntegrated, ClaimRefresh(false), PassesExhausted, and ExhaustedByMove.
func TestIntegrationClientRecoverIntegratedAndPassExhaustionQueries(t *testing.T) {
	sess := &Session{}
	ObserveIntegrationKernels(sess, func(tr IntegrationClientTrace) {
		if tr.Accepted && tr.Actual != tr.Expected {
			t.Errorf("event %T diverged: actual %+v != expected %+v", tr.Event, tr.Actual, tr.Expected)
		}
	}, nil, nil)

	state := &integrationOperation{Schema: 1}
	tr := &integrationClientTracker{}

	// Exhaust all 3 passes via PrepTargetMoved.
	for range integrationMaxPasses {
		if _, ok := sess.stepIntegrationClient(state, tr, integrationclient.PrepTargetMoved{}, func() {
			tr.passes++
			tr.lastMoved = true
			tr.carriedCleared = true
		}); !ok {
			t.Fatal("PrepTargetMoved within budget must succeed")
		}
	}
	cur := projectIntegrationClientState(state, tr)
	if !integrationclient.PassesExhausted(cur, integrationClientParams) || !integrationclient.ExhaustedByMove(cur, integrationClientParams) {
		t.Fatalf("expected PassesExhausted && ExhaustedByMove, got %+v", cur)
	}
	if integrationclient.CanNewAttempt(cur, integrationClientParams) {
		t.Fatal("CanNewAttempt must be false when passes are exhausted")
	}

	// NewInvocation clears exhaustion; Prepare + ClaimRefresh(false) carries merge; RecoverIntegrated finishes.
	_, _ = sess.stepIntegrationClient(state, tr, integrationclient.NewInvocation{}, func() {
		tr.passes = 0
		tr.refreshed = false
		tr.lastMoved = false
	})
	a1 := &integrationAttempt{
		Request: api.IntegrationRequest{ExecutionID: "exec-rec", ViaAutoMerge: true, ViaCommit: strings.Repeat("b", 40)},
		Actions: map[string]*integrationActionCall{},
	}
	_, ok := sess.stepIntegrationClient(state, tr, integrationclient.Prepare{AutoMerge: true}, func() {
		state.Attempts = append(state.Attempts, a1)
		tr.carriedCleared = false
		tr.lastMoved = false
	})
	if !ok {
		t.Fatal("Prepare after NewInvocation must succeed")
	}
	_, ok = sess.stepIntegrationClient(state, tr, integrationclient.ClaimRefresh{Ok: false}, func() {
		tr.refreshed = true
		a1.Failed = true
		tr.carriedCleared = false
	})
	if !ok {
		t.Fatal("ClaimRefresh(false) must succeed")
	}
	res := api.Integration{ID: "refs/heads/v2", Phase: "integrated"}
	_, ok = sess.stepIntegrationClient(state, tr, integrationclient.RecoverIntegrated{}, func() {
		state.Result = &res
	})
	if !ok {
		t.Fatal("RecoverIntegrated must succeed after an attempt exists")
	}
}

// TestIntegrationActionProjectionRefinesEveryKernelEvent checks every
// IntegrationAction event, CallId key-identity preservation/advancement,
// observation budget exhaustion, and refusal (including negative controls).
func TestIntegrationActionProjectionRefinesEveryKernelEvent(t *testing.T) {
	sess := &Session{}
	ObserveIntegrationKernels(sess, nil, func(tr IntegrationActionTrace) {
		if tr.Accepted && tr.Actual != tr.Expected {
			t.Errorf("action %s event %T diverged: actual %+v != expected %+v", tr.Action, tr.Event, tr.Actual, tr.Expected)
		}
		if !tr.Accepted && tr.Actual != tr.Before {
			t.Errorf("action %s refused event %T mutated state: actual %+v != before %+v", tr.Action, tr.Event, tr.Actual, tr.Before)
		}
	}, nil)

	tr := &integrationClientTracker{}
	attempt := &integrationAttempt{
		Request: api.IntegrationRequest{ExecutionID: "exec-act"},
		Actions: map[string]*integrationActionCall{},
	}
	var obs uint64

	// Two moves succeed (obs 0->1->2), third move hits budget exhaustion (maxObs=3).
	for i := range 2 {
		if _, ok := sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.ObserveConfirmMove{Contains: true, ExecMatch: true}, nil, func(next integrationaction.State) {
			obs = next.ObsCount
		}); !ok {
			t.Fatalf("ObserveConfirmMove #%d must succeed", i+1)
		}
	}
	cur := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs)
	if cur.CallId != 0 {
		t.Fatalf("idle call must project CallId=0, got %d", cur.CallId)
	}
	if !integrationaction.ObsBudgetExhausted(cur, integrationActionParams) {
		t.Fatalf("expected ObsBudgetExhausted at obs=%d", obs)
	}
	if _, ok := sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.ObserveConfirmMove{Contains: true, ExecMatch: true}, nil, nil); ok {
		t.Fatal("ObserveConfirmMove must be refused at budget exhaustion")
	}
	// Negative controls: StageCall(confirm) refuses !contains, !targetStable, and !execMatch.
	for _, ev := range []integrationaction.StageCall{
		{Kind: integrationaction.ActionKindConfirm, ExecMatch: true, Contains: false, TargetStable: true},
		{Kind: integrationaction.ActionKindConfirm, ExecMatch: true, Contains: true, TargetStable: false},
		{Kind: integrationaction.ActionKindConfirm, ExecMatch: false, Contains: true, TargetStable: true},
	} {
		if _, ok := sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, ev, nil, nil); ok {
			t.Fatalf("StageCall %+v must be refused", ev)
		}
	}

	// Stage -> SendUncertain (stays pending & keeps CallId=1) -> SendKnownFailure
	// -> re-Stage (advances CallId=2) -> SendSucceeded -> ReplaySucceeded.
	if _, ok := sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.StageCall{Kind: integrationaction.ActionKindConfirm, ExecMatch: true, Contains: true, TargetStable: true}, nil, func(next integrationaction.State) {
		attempt.Actions["confirm"] = &integrationActionCall{Key: "c1"}
		obs = next.ObsCount
	}); !ok {
		t.Fatal("StageCall(confirm) with verified facts must succeed")
	}
	if got := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs); !integrationaction.NeedsRpc(got, integrationActionParams) || got.CallId != 1 {
		t.Fatalf("staged call must satisfy NeedsRpc=true and CallId=1, got %+v", got)
	}
	if _, ok := sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.SendUncertain{}, nil, nil); !ok {
		t.Fatal("SendUncertain must succeed and preserve pending")
	}
	if got := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs); got.CallId != 1 {
		t.Fatalf("SendUncertain must keep CallId=1, got %+v", got)
	}
	if _, ok := sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.SendKnownFailure{}, nil, func(_ integrationaction.State) {
		attempt.Actions["confirm"].Failed = true
	}); !ok {
		t.Fatal("SendKnownFailure must succeed")
	}
	if !integrationaction.CanStage(projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs), integrationActionParams) {
		t.Fatal("failed call must allow re-staging")
	}
	if _, ok := sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.StageCall{Kind: integrationaction.ActionKindConfirm, ExecMatch: true, Contains: true, TargetStable: true}, nil, func(next integrationaction.State) {
		attempt.Actions["confirm"] = &integrationActionCall{Key: "c2"}
		obs = next.ObsCount
	}); !ok {
		t.Fatal("re-staging after failure must succeed")
	}
	if got := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs); got.CallId != 2 {
		t.Fatalf("re-staged call must advance CallId to 2, got %+v", got)
	}
	res := api.Integration{ID: "refs/heads/v2", Phase: "integrated"}
	if _, ok := sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.SendSucceeded{}, nil, func(_ integrationaction.State) {
		attempt.Actions["confirm"].Result = &res
	}); !ok {
		t.Fatal("SendSucceeded must succeed")
	}
	if got := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs); !integrationaction.HasSavedResult(got, integrationActionParams) || got.CallId != 2 {
		t.Fatalf("succeeded call must satisfy HasSavedResult=true and CallId=2, got %+v", got)
	}
	if _, ok := sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.ReplaySucceeded{}, nil, nil); !ok {
		t.Fatal("ReplaySucceeded must succeed")
	}

	// PMQA-004 negative controls: verify that CallId projection detects both
	// illegal key regeneration on SendUncertain and illegal stale-key reuse on re-stage.
	t.Run("CallId projection catches key mutation on SendUncertain and key reuse on re-stage", func(t *testing.T) {
		var mismatches []IntegrationActionTrace
		negSess := &Session{}
		ObserveIntegrationKernels(negSess, nil, func(trace IntegrationActionTrace) {
			if trace.Accepted && trace.Actual != trace.Expected {
				mismatches = append(mismatches, trace)
			}
		}, nil)
		negTr := &integrationClientTracker{}
		negAttempt := &integrationAttempt{
			Request: api.IntegrationRequest{ExecutionID: "exec-neg"},
			Actions: map[string]*integrationActionCall{"release": {Key: "key-1"}},
		}
		var negObs uint64
		// Mutating call.Key during SendUncertain must diverge from expected CallId=1.
		_, ok := negSess.stepActionAndClient(nil, negTr, negAttempt, "release", integrationaction.ActionKindRelease, &negObs, integrationaction.SendUncertain{}, nil, func(_ integrationaction.State) {
			negAttempt.Actions["release"].Key = "key-mutated"
		})
		if !ok || len(mismatches) != 1 || mismatches[0].Expected.CallId != 1 || mismatches[0].Actual.CallId != 2 {
			t.Fatalf("expected CallId mismatch (expected 1, actual 2) on mutated SendUncertain key, got ok=%v mismatches=%+v", ok, mismatches)
		}
		// Re-staging after failure with the SAME key must diverge from expected CallId+1.
		mismatches = nil
		negTr2 := &integrationClientTracker{}
		negAttempt2 := &integrationAttempt{
			Request: api.IntegrationRequest{ExecutionID: "exec-neg2"},
			Actions: map[string]*integrationActionCall{"release": {Key: "key-old", Failed: true}},
		}
		_, ok = negSess.stepActionAndClient(nil, negTr2, negAttempt2, "release", integrationaction.ActionKindRelease, &negObs, integrationaction.StageCall{Kind: integrationaction.ActionKindRelease, ExecMatch: true}, nil, func(_ integrationaction.State) {
			negAttempt2.Actions["release"] = &integrationActionCall{Key: "key-old"}
		})
		if !ok || len(mismatches) != 1 || mismatches[0].Expected.CallId != 2 || mismatches[0].Actual.CallId != 1 {
			t.Fatalf("expected CallId mismatch (expected 2, actual 1) on reused failed key, got ok=%v mismatches=%+v", ok, mismatches)
		}
	})
}

// TestIntegrationGuardsLazyShortCircuiting proves that lazy guard wrappers avoid
// unnecessary Git subprocesses and RPCs when early guards fail.
func TestIntegrationGuardsLazyShortCircuiting(t *testing.T) {
	// Put a failing fake git on PATH to prove zero git subprocesses are spawned
	// when lazy guards short-circuit.
	emptyBin := t.TempDir()
	failGit := filepath.Join(emptyBin, "git")
	if err := os.WriteFile(failGit, []byte("#!/bin/sh\necho unexpected git call >&2\nexit 99\n"), 0o700); err != nil {
		t.Fatal(err)
	}
	origPath := os.Getenv("PATH")

	t.Run("adoptAutoMerge short-circuits before git rev-parse", func(t *testing.T) {
		t.Setenv("PATH", emptyBin)
		sess := &Session{}
		req := &api.IntegrationRequest{ExpectedTarget: "t1", Commit: "c1"}
		carried := &api.IntegrationRequest{ExecutionID: "old", ExpectedTarget: "t2", Commit: "c1", ViaCommit: "m1"}
		adopted, err := sess.adoptAutoMerge(t.Context(), t.TempDir(), nil, carried, req, "c1")
		if err != nil || adopted {
			t.Fatalf("target mismatch must short-circuit without calling git: adopted=%v err=%v", adopted, err)
		}
		adopted, err = sess.adoptAutoMerge(t.Context(), t.TempDir(), nil, nil, req, "c1")
		if err != nil || adopted {
			t.Fatalf("nil carried must short-circuit without calling git: adopted=%v err=%v", adopted, err)
		}
	})

	t.Run("integrationMoved short-circuits before integrationTarget on transport error", func(t *testing.T) {
		t.Setenv("PATH", emptyBin)
		sess := &Session{}
		attempt := &integrationAttempt{Request: api.IntegrationRequest{TargetRef: "refs/heads/v2", ExpectedTarget: "t1"}}
		moved, err := sess.integrationMoved(t.Context(), t.TempDir(), attempt, errors.New("connection reset"))
		if err != nil || moved {
			t.Fatalf("transport error must short-circuit without calling git: moved=%v err=%v", moved, err)
		}
	})

	t.Run("confirmObserve short-circuits before re-observing when not contained", func(t *testing.T) {
		t.Setenv("PATH", origPath)
		dir := t.TempDir()
		runTestGit(t, dir, "init", "-q", "-b", "v2")
		if err := os.WriteFile(filepath.Join(dir, "a.txt"), []byte("base\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, dir, "add", "a.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "base")
		base := runTestGit(t, dir, "rev-parse", "HEAD")
		// Create a diverged commit not contained in base.
		runTestGit(t, dir, "checkout", "-q", "-b", "feature")
		if err := os.WriteFile(filepath.Join(dir, "b.txt"), []byte("feat\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, dir, "add", "b.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "feat")
		feat := runTestGit(t, dir, "rev-parse", "HEAD")
		runTestGit(t, dir, "checkout", "-q", "v2")

		bare := t.TempDir()
		runTestGit(t, bare, "init", "-q", "--bare")
		runTestGit(t, dir, "remote", "add", "origin", bare)
		runTestGit(t, dir, "push", "-q", "origin", "refs/heads/v2:refs/heads/v2")

		// Wrap git to count ls-remote target-observation Git calls directly (AC 8).
		realGit, err := exec.LookPath("git")
		if err != nil {
			t.Fatal(err)
		}
		spyBin := t.TempDir()
		lsRemoteLog := filepath.Join(t.TempDir(), "ls-remote.log")
		spyGit := filepath.Join(spyBin, "git")
		spyScript := "#!/bin/sh\ncase \"$*\" in *\"ls-remote\"*) echo \"$*\" >> \"$KANDER_TEST_LSREMOTE_LOG\";; esac\nexec \"$KANDER_TEST_REAL_GIT\" \"$@\"\n"
		if err := os.WriteFile(spyGit, []byte(spyScript), 0o700); err != nil {
			t.Fatal(err)
		}
		t.Setenv("KANDER_TEST_REAL_GIT", realGit)
		t.Setenv("KANDER_TEST_LSREMOTE_LOG", lsRemoteLog)
		t.Setenv("PATH", spyBin+string(os.PathListSeparator)+origPath)

		obsCalls := 0
		fakeProj := &countingObservationProject{
			onObs: func() (api.IntegrationObservation, error) {
				obsCalls++
				return api.IntegrationObservation{
					Ticket: "ticket-1",
					Integration: &api.Integration{
						ID:       api.IntegrationID("refs/heads/v2"),
						Revision: 1,
						Request:  api.IntegrationRequest{ExecutionID: "exec-1"},
					},
				}, nil
			},
		}
		sess := &Session{
			Project: fakeProj,
			Info:    api.Project{Remote: bare},
		}
		var guardEvents []integrationclientguards.Event
		ObserveIntegrationKernels(sess, nil, nil, func(tr IntegrationGuardTrace) {
			guardEvents = append(guardEvents, tr.Event)
		})
		state := &integrationOperation{Schema: 1}
		attempt := &integrationAttempt{
			Request: api.IntegrationRequest{
				TargetRef:      "refs/heads/v2",
				Commit:         feat,
				ExpectedTarget: base,
				ExecutionID:    "exec-1",
			},
			Claimed: true,
			Actions: map[string]*integrationActionCall{},
		}
		state.Attempts = []*integrationAttempt{attempt}
		_, err = sess.integrationActionCall(t.Context(), dir, nil, state, &integrationClientTracker{}, attempt, "confirm", client.Claim{})
		if err == nil || !strings.Contains(err.Error(), "unresolved") {
			t.Fatalf("confirm without containment must fail with recovery_required: %v", err)
		}
		// Only the initial observation (1 RPC + 1 ls-remote) before the confirm loop
		// may run; both the inner re-observation RPC and inner ls-remote Git call
		// must be skipped when !contains.
		if obsCalls != 1 {
			t.Fatalf("expected exactly 1 IntegrationObservation call (lazy short-circuit), got %d", obsCalls)
		}
		rawLS, err := os.ReadFile(lsRemoteLog)
		if err != nil {
			t.Fatalf("read ls-remote log: %v", err)
		}
		lsCalls := len(strings.Split(strings.TrimSpace(string(rawLS)), "\n"))
		if lsCalls != 1 {
			t.Fatalf("expected exactly 1 git ls-remote call (lazy short-circuit), got %d: %q", lsCalls, string(rawLS))
		}
		foundShortCircuit := false
		for _, ev := range guardEvents {
			if co, ok := ev.(integrationclientguards.ConfirmObserve); ok && !co.Contains {
				foundShortCircuit = true
			}
		}
		if !foundShortCircuit {
			t.Fatalf("expected ConfirmObserve{Contains:false} guard evaluation, saw %+v", guardEvents)
		}
	})

	t.Run("findReplay and verifyReplay negative controls and lazy short-circuit", func(t *testing.T) {
		t.Setenv("PATH", origPath)
		dir := t.TempDir()
		runTestGit(t, dir, "init", "-q", "-b", "v2")
		if err := os.WriteFile(filepath.Join(dir, "base.txt"), []byte("base\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, dir, "add", "base.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "base")
		base := runTestGit(t, dir, "rev-parse", "HEAD")

		// Branch A: merge commit in review range.
		runTestGit(t, dir, "checkout", "-q", "-b", "side", base)
		if err := os.WriteFile(filepath.Join(dir, "s.txt"), []byte("side\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, dir, "add", "s.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "side")
		side := runTestGit(t, dir, "rev-parse", "HEAD")

		runTestGit(t, dir, "checkout", "-q", "v2")
		if err := os.WriteFile(filepath.Join(dir, "m.txt"), []byte("main\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, dir, "add", "m.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "main")
		mainCommit := runTestGit(t, dir, "rev-parse", "HEAD")
		runTestGit(t, dir, "merge", "-q", "--no-edit", side)
		merged := runTestGit(t, dir, "rev-parse", "HEAD")

		// Branch B: different patch for verifyReplay negative control.
		runTestGit(t, dir, "checkout", "-q", "-b", "other", base)
		if err := os.WriteFile(filepath.Join(dir, "m.txt"), []byte("different\n"), 0o600); err != nil {
			t.Fatal(err)
		}
		runTestGit(t, dir, "add", "m.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "different")
		otherCommit := runTestGit(t, dir, "rev-parse", "HEAD")

		bare := t.TempDir()
		runTestGit(t, bare, "init", "-q", "--bare")
		runTestGit(t, dir, "remote", "add", "origin", bare)
		runTestGit(t, dir, "push", "-q", "origin", "v2", "other")

		sess := &Session{Info: api.Project{Remote: bare}}
		// Merge in review range rejected by ReplayRangeOk.
		rep, err := sess.findReplay(t.Context(), dir, base, merged, otherCommit)
		if err != nil || rep != nil {
			t.Fatalf("merge in review range must return nil replay: rep=%+v err=%v", rep, err)
		}
		// Empty review range rejected by ReplayRangeOk.
		rep, err = sess.findReplay(t.Context(), dir, base, base, otherCommit)
		if err != nil || rep != nil {
			t.Fatalf("empty review range must return nil replay: rep=%+v err=%v", rep, err)
		}
		// verifyReplay rejects empty range, merge-containing range, and non-equal patches.
		for _, tc := range []struct {
			name   string
			replay api.IntegrationReplay
		}{
			{"empty review range", api.IntegrationReplay{ReviewBase: base, ReviewTarget: base, ReplayBase: base, ReplayTarget: otherCommit}},
			{"merge in review range", api.IntegrationReplay{ReviewBase: base, ReviewTarget: merged, ReplayBase: base, ReplayTarget: otherCommit}},
			{"non-equal patch", api.IntegrationReplay{ReviewBase: base, ReviewTarget: mainCommit, ReplayBase: base, ReplayTarget: otherCommit}},
		} {
			if err := sess.verifyReplay(t.Context(), dir, tc.replay); err == nil || !strings.Contains(err.Error(), "unresolved") {
				t.Fatalf("verifyReplay(%s) must return recovery_required: %v", tc.name, err)
			}
		}

		// Over-limit (> replayMaxCommits) Git negative control: synthesize 257 linear
		// commits with git fast-import and assert both findReplay and verifyReplay
		// reject via RevWithinMax=false before scanning target history or patches.
		var fi strings.Builder
		fi.WriteString("commit refs/heads/overlimit\n")
		fi.WriteString("mark :1\n")
		fi.WriteString("committer Kernel Test <kernel@example.invalid> 1700000000 +0000\n")
		fi.WriteString("data 4\nc001\n")
		fi.WriteString("from " + base + "\n")
		fi.WriteString("M 100644 inline over.txt\ndata 2\n0\n\n")
		for i := 2; i <= replayMaxCommits+1; i++ {
			fi.WriteString("commit refs/heads/overlimit\n")
			fi.WriteString("committer Kernel Test <kernel@example.invalid> 1700000000 +0000\n")
			fi.WriteString("data 4\nstep\n")
			fi.WriteString("M 100644 inline over.txt\ndata 2\n1\n\n")
		}
		importCmd := exec.CommandContext(t.Context(), "git", "-C", dir, "fast-import", "--quiet")
		importCmd.Stdin = strings.NewReader(fi.String())
		if out, err := importCmd.CombinedOutput(); err != nil {
			t.Fatalf("git fast-import: %s (%v)", out, err)
		}
		overTip := runTestGit(t, dir, "rev-parse", "refs/heads/overlimit")

		var overGuards []IntegrationGuardTrace
		ObserveIntegrationKernels(sess, nil, nil, func(tr IntegrationGuardTrace) {
			overGuards = append(overGuards, tr)
		})
		rep, err = sess.findReplay(t.Context(), dir, base, overTip, otherCommit)
		if err != nil || rep != nil {
			t.Fatalf("over-limit review range must return nil replay: rep=%+v err=%v", rep, err)
		}
		sawRangeOverLimit := false
		for _, g := range overGuards {
			if rr, ok := g.Event.(integrationclientguards.ReplayRangeOk); ok && !rr.RevWithinMax && !g.Accepted {
				sawRangeOverLimit = true
			}
		}
		if !sawRangeOverLimit {
			t.Fatalf("expected ReplayRangeOk{RevWithinMax:false} rejection, saw %+v", overGuards)
		}
		overGuards = nil
		err = sess.verifyReplay(t.Context(), dir, api.IntegrationReplay{
			ReviewBase: base, ReviewTarget: overTip, ReplayBase: base, ReplayTarget: otherCommit,
		})
		if err == nil || !strings.Contains(err.Error(), "unresolved") {
			t.Fatalf("over-limit verifyReplay must return recovery_required: %v", err)
		}
		sawVerifyOverLimit := false
		for _, g := range overGuards {
			if vr, ok := g.Event.(integrationclientguards.VerifyReplayOk); ok && !vr.RevWithinMax && !g.Accepted {
				sawVerifyOverLimit = true
			}
		}
		if !sawVerifyOverLimit {
			t.Fatalf("expected VerifyReplayOk{RevWithinMax:false} rejection, saw %+v", overGuards)
		}
	})
}

type countingObservationProject struct {
	ProjectService
	onObs func() (api.IntegrationObservation, error)
}

func (c *countingObservationProject) IntegrationObservation(_ context.Context, _ string) (api.IntegrationObservation, error) {
	return c.onObs()
}

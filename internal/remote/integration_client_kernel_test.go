package remote

import (
	"context"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/statemachine/integrationaction"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclient"
	"github.com/dualface/kander/v2/internal/statemachine/integrationclientguards"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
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
	testassert.NoErr(t, err, "git %v: %s (%v)", args, out, err)
	return strings.TrimSpace(string(out))
}

func TestIntegrationClientProjectionRefinesEveryKernelEvent(t *testing.T) {
	var seen []IntegrationClientTrace
	sess := &Session{}
	ObserveIntegrationKernels(sess, func(tr IntegrationClientTrace) {
		seen = append(seen, tr)
		testassert.CheckFalse(t, tr.Accepted && tr.Actual != tr.Expected, "accepted event %T diverged: actual %+v != expected %+v", tr.Event, tr.Actual, tr.Expected)
		testassert.CheckFalse(t, !tr.Accepted && tr.Actual != tr.Before, "refused event %T mutated state: actual %+v != before %+v", tr.Event, tr.Actual, tr.Before)
	}, nil, nil)

	state := &integrationOperation{Schema: 1}
	tr := &integrationClientTracker{}
	testassert.Eq(t, projectIntegrationClientState(state, tr), integrationclient.Initial(integrationClientParams), "initial projection")
	testassert.
		False(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.Prepare{Contained: true, AutoMerge: true}, nil)), "Prepare(contained=true, autoMerge=true) must be refused")
	testassert.
		False(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.Prepare{AutoMerge: true, AdoptCarried: true}, nil)), "Prepare(adoptCarried=true) without carried merge must be refused")
	testassert.
		True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.PrepTargetMoved{}, func() { tr.passes++; tr.lastMoved = true; tr.carriedCleared = true })), "PrepTargetMoved must succeed")

	a1 := &integrationAttempt{
		Request: api.IntegrationRequest{ExecutionID: "exec-1", ViaAutoMerge: true, ViaCommit: strings.Repeat("a", 40)},
		Actions: map[string]*integrationActionCall{},
	}
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.Prepare{AutoMerge: true}, func() {
		state.Attempts = append(state.Attempts, a1)
		tr.carriedCleared = false
		tr.lastMoved = false
		tr.serverPushing = false
	})), "Prepare auto-merge attempt must succeed")
	testassert.
		True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.ClaimRefresh{Ok: true}, func() { tr.refreshed = true })), "ClaimRefresh(true) must succeed")
	testassert.
		False(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.ClaimRefresh{Ok: true}, nil)), "second ClaimRefresh in same invocation must be refused")
	testassert.
		True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.Claim{Ok: false}, func() { a1.Failed = true; tr.carriedCleared = false })), "Claim(false) must succeed")
	testassert.True(t, integrationclient.HasCarriedMerge(projectIntegrationClientState(state, tr), integrationClientParams), "failed auto-merge attempt must project HasCarriedMerge=true")
	testassert.
		True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.NewInvocation{}, func() { tr.passes = 0; tr.refreshed = false; tr.lastMoved = false })), "NewInvocation must succeed")

	a2 := &integrationAttempt{
		Request: api.IntegrationRequest{ExecutionID: "exec-2", ViaAutoMerge: true, ViaCommit: strings.Repeat("a", 40)},
		Actions: map[string]*integrationActionCall{},
	}
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.Prepare{AutoMerge: true, AdoptCarried: true}, func() { state.Attempts = append(state.Attempts, a2); tr.carriedCleared = false; tr.lastMoved = false })), "Prepare(adoptCarried=true) from carried merge must succeed")
	testassert.
		True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.Claim{Ok: true}, func() { a2.Claimed = true })), "Claim(true) must succeed")
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.EnterPushing{}, func() { tr.serverPushing = true })), "EnterPushing must succeed")
	relCall := &integrationActionCall{Key: "rel-1"}
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.StartRelease{}, func() { a2.Actions["release"] = relCall })), "StartRelease must succeed")
	testassert.
		False(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.ConfirmOk{}, nil)), "ConfirmOk while releasing=true must be refused")
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.ReleaseFailed{}, func() { relCall.Failed = true })), "ReleaseFailed must succeed")

	got := projectIntegrationClientState(state, tr)
	testassert.False(t, got.Attempt != integrationclient.AttemptPhasePushing || got.Releasing, "after ReleaseFailed: got %+v", got)
	a2.Actions["release"] = &integrationActionCall{Key: "rel-2"}

	a2.Actions["release"].Failed = true
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.StartRelease{}, func() { a2.Actions["release"] = &integrationActionCall{Key: "rel-2"} })), "re-staged StartRelease must succeed")
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.Retire{Carry: true, Moved: false}, func() {
		a2.Retired, a2.RetiredFor = true, retireClaimEnded
		tr.passes++
		tr.lastMoved = false
		tr.carriedCleared = false
		tr.serverPushing = false
	})), "Retire(carry=true) must succeed")

	a3 := &integrationAttempt{
		Request: api.IntegrationRequest{ExecutionID: "exec-3", AlreadyContained: true},
		Actions: map[string]*integrationActionCall{},
	}
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.Prepare{Contained: true}, func() {
		state.Attempts = append(state.Attempts, a3)
		tr.carriedCleared = false
		tr.lastMoved = false
		tr.serverPushing = false
	})), "Prepare(contained=true) must succeed")
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.Claim{Ok: true}, func() { a3.Claimed = true })), "Claim(true) on contained attempt must succeed")
	testassert.
		False(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.EnterPushing{}, nil)), "EnterPushing on contained attempt must be refused")
	res := api.Integration{ID: "refs/heads/v2", Phase: "integrated"}
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.ConfirmOk{}, func() { state.Result = &res })), "ConfirmOk on contained claimed attempt must succeed")
	testassert.True(t, integrationclient.IsComplete(projectIntegrationClientState(state, tr), integrationClientParams), "finished op must satisfy IsComplete")
	testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.CleanupDone{}, func() { tr.cleaned = true })), "CleanupDone must succeed")
	if got := projectIntegrationClientState(state, tr); got.Op != integrationclient.OpPhaseCleaned || got.MergeRef != integrationclient.MergeRefStateAbsent {
		t.Fatalf("after CleanupDone: got %+v", got)
	}
	testassert.False(t, len(seen) < 16, "expected at least 16 observed client steps, got %d", len(seen))
}

func TestIntegrationClientRecoverIntegratedAndPassExhaustionQueries(t *testing.T) {
	sess := &Session{}
	ObserveIntegrationKernels(sess, func(tr IntegrationClientTrace) {
		testassert.CheckFalse(t, tr.Accepted && tr.Actual != tr.Expected, "event %T diverged: actual %+v != expected %+v", tr.Event, tr.Actual, tr.Expected)
	}, nil, nil)

	state := &integrationOperation{Schema: 1}
	tr := &integrationClientTracker{}

	for range integrationMaxPasses {
		testassert.True(t, testassert.OkOf(sess.stepIntegrationClient(state, tr, integrationclient.PrepTargetMoved{}, func() { tr.passes++; tr.lastMoved = true; tr.carriedCleared = true })), "PrepTargetMoved within budget must succeed")
	}
	cur := projectIntegrationClientState(state, tr)
	testassert.False(t, !integrationclient.PassesExhausted(cur, integrationClientParams) || !integrationclient.ExhaustedByMove(cur, integrationClientParams), "expected PassesExhausted && ExhaustedByMove, got %+v", cur)
	testassert.False(t, integrationclient.CanNewAttempt(cur, integrationClientParams), "CanNewAttempt must be false when passes are exhausted")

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
	testassert.True(t, ok, "Prepare after NewInvocation must succeed")
	_, ok = sess.stepIntegrationClient(state, tr, integrationclient.ClaimRefresh{Ok: false}, func() {
		tr.refreshed = true
		a1.Failed = true
		tr.carriedCleared = false
	})
	testassert.True(t, ok, "ClaimRefresh(false) must succeed")
	res := api.Integration{ID: "refs/heads/v2", Phase: "integrated"}
	_, ok = sess.stepIntegrationClient(state, tr, integrationclient.RecoverIntegrated{}, func() {
		state.Result = &res
	})
	testassert.True(t, ok, "RecoverIntegrated must succeed after an attempt exists")
}

func TestIntegrationActionProjectionRefinesEveryKernelEvent(t *testing.T) {
	sess := &Session{}
	ObserveIntegrationKernels(sess, nil, func(tr IntegrationActionTrace) {
		testassert.CheckFalse(t, tr.Accepted && tr.Actual != tr.Expected, "action %s event %T diverged: actual %+v != expected %+v", tr.Action, tr.Event, tr.Actual, tr.Expected)
		testassert.CheckFalse(t, !tr.Accepted && tr.Actual != tr.Before, "action %s refused event %T mutated state: actual %+v != before %+v", tr.Action, tr.Event, tr.Actual, tr.Before)
	}, nil)

	tr := &integrationClientTracker{}
	attempt := &integrationAttempt{
		Request: api.IntegrationRequest{ExecutionID: "exec-act"},
		Actions: map[string]*integrationActionCall{},
	}
	var obs uint64

	for i := range 2 {
		testassert.True(t, testassert.OkOf(sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.ObserveConfirmMove{Contains: true, ExecMatch: true}, nil, func(next integrationaction.State) { obs = next.ObsCount })), "ObserveConfirmMove #%d must succeed", i+1)
	}
	cur := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs)
	testassert.Eq(t, cur.CallId, 0, "idle call must project CallId=0,")
	testassert.True(t, integrationaction.ObsBudgetExhausted(cur, integrationActionParams), "expected ObsBudgetExhausted at obs=%d", obs)
	testassert.False(t, testassert.OkOf(sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.ObserveConfirmMove{Contains: true, ExecMatch: true}, nil, nil)), "ObserveConfirmMove must be refused at budget exhaustion")

	for _, ev := range []integrationaction.StageCall{
		{Kind: integrationaction.ActionKindConfirm, ExecMatch: true, Contains: false, TargetStable: true},
		{Kind: integrationaction.ActionKindConfirm, ExecMatch: true, Contains: true, TargetStable: false},
		{Kind: integrationaction.ActionKindConfirm, ExecMatch: false, Contains: true, TargetStable: true},
	} {
		testassert.False(t, testassert.OkOf(sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, ev, nil, nil)), "StageCall %+v must be refused", ev)
	}
	testassert.
		True(t, testassert.OkOf(sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.StageCall{Kind: integrationaction.ActionKindConfirm, ExecMatch: true, Contains: true, TargetStable: true}, nil, func(next integrationaction.State) {
			attempt.Actions["confirm"] = &integrationActionCall{Key: "c1"}
			obs = next.ObsCount
		})), "StageCall(confirm) with verified facts must succeed")
	got := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs)
	testassert.False(t, !integrationaction.NeedsRpc(got, integrationActionParams) || got.CallId != 1, "staged call must satisfy NeedsRpc=true and CallId=1, got %+v", got)
	testassert.True(t, testassert.OkOf(sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.SendUncertain{}, nil, nil)), "SendUncertain must succeed and preserve pending")
	if got := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs); got.CallId != 1 {
		t.Fatalf("SendUncertain must keep CallId=1, got %+v", got)
	}
	testassert.True(t, testassert.OkOf(sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.SendKnownFailure{}, nil, func(_ integrationaction.State) { attempt.Actions["confirm"].Failed = true })), "SendKnownFailure must succeed")
	testassert.True(t, integrationaction.CanStage(projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs), integrationActionParams), "failed call must allow re-staging")
	testassert.True(t, testassert.OkOf(sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.StageCall{Kind: integrationaction.ActionKindConfirm, ExecMatch: true, Contains: true, TargetStable: true}, nil, func(next integrationaction.State) {
		attempt.Actions["confirm"] = &integrationActionCall{Key: "c2"}
		obs = next.ObsCount
	})), "re-staging after failure must succeed")
	if got := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs); got.CallId != 2 {
		t.Fatalf("re-staged call must advance CallId to 2, got %+v", got)
	}
	res := api.Integration{ID: "refs/heads/v2", Phase: "integrated"}
	testassert.True(t, testassert.OkOf(sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.SendSucceeded{}, nil, func(_ integrationaction.State) { attempt.Actions["confirm"].Result = &res })), "SendSucceeded must succeed")
	if got := projectIntegrationActionState(tr, attempt, "confirm", integrationaction.ActionKindConfirm, obs); !integrationaction.HasSavedResult(got, integrationActionParams) || got.CallId != 2 {
		t.Fatalf("succeeded call must satisfy HasSavedResult=true and CallId=2, got %+v", got)
	}
	testassert.True(t, testassert.OkOf(sess.stepActionAndClient(nil, tr, attempt, "confirm", integrationaction.ActionKindConfirm, &obs, integrationaction.ReplaySucceeded{}, nil, nil)), "ReplaySucceeded must succeed")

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

		_, ok := negSess.stepActionAndClient(nil, negTr, negAttempt, "release", integrationaction.ActionKindRelease, &negObs, integrationaction.SendUncertain{}, nil, func(_ integrationaction.State) {
			negAttempt.Actions["release"].Key = "key-mutated"
		})
		testassert.False(t, !ok || len(mismatches) != 1 || mismatches[0].Expected.CallId != 1 || mismatches[0].Actual.CallId != 2, "expected CallId mismatch (expected 1, actual 2) on mutated SendUncertain key, got ok=%v mismatches=%+v", ok, mismatches)

		mismatches = nil
		negTr2 := &integrationClientTracker{}
		negAttempt2 := &integrationAttempt{
			Request: api.IntegrationRequest{ExecutionID: "exec-neg2"},
			Actions: map[string]*integrationActionCall{"release": {Key: "key-old", Failed: true}},
		}
		_, ok = negSess.stepActionAndClient(nil, negTr2, negAttempt2, "release", integrationaction.ActionKindRelease, &negObs, integrationaction.StageCall{Kind: integrationaction.ActionKindRelease, ExecMatch: true}, nil, func(_ integrationaction.State) {
			negAttempt2.Actions["release"] = &integrationActionCall{Key: "key-old"}
		})
		testassert.False(t, !ok || len(mismatches) != 1 || mismatches[0].Expected.CallId != 2 || mismatches[0].Actual.CallId != 1, "expected CallId mismatch (expected 2, actual 1) on reused failed key, got ok=%v mismatches=%+v", ok, mismatches)
	})
}

const (
	envSpyGitFail  = "KANDER_TEST_SPY_GIT_FAIL"
	envSpyGitReal  = "KANDER_TEST_REAL_GIT"
	envSpyGitLog   = "KANDER_TEST_LSREMOTE_LOG"
	envSpyGitDepth = "KANDER_TEST_SPY_GIT_DEPTH"
	spyGitMaxDepth = 8
)

func isSpyGitInvocation() bool {
	if self, err := os.Executable(); err == nil {
		if strings.EqualFold(strings.TrimSuffix(filepath.Base(self), ".exe"), "git") {
			return true
		}
	}
	if len(os.Args) > 0 {
		return strings.EqualFold(strings.TrimSuffix(filepath.Base(os.Args[0]), ".exe"), "git")
	}
	return false
}

func maybeRunSpyGit() {
	if !isSpyGitInvocation() {
		return
	}
	if os.Getenv(envSpyGitFail) == "1" {
		fmt.Fprintln(os.Stderr, "unexpected git call")
		os.Exit(99)
	}
	realGit := os.Getenv(envSpyGitReal)
	if realGit == "" {
		return
	}
	self, err := os.Executable()
	if err != nil {
		fmt.Fprintf(os.Stderr, "spy git: %v\n", err)
		os.Exit(127)
	}
	selfInfo, err := os.Stat(self)
	if err != nil {
		fmt.Fprintf(os.Stderr, "spy git: %v\n", err)
		os.Exit(127)
	}
	realInfo, err := os.Stat(realGit)
	if err != nil {
		fmt.Fprintf(os.Stderr, "spy git: %v\n", err)
		os.Exit(127)
	}
	if os.SameFile(selfInfo, realInfo) {
		fmt.Fprintf(os.Stderr, "spy git: %s points to spy binary\n", envSpyGitReal)
		os.Exit(127)
	}
	depth := 0
	if raw := os.Getenv(envSpyGitDepth); raw != "" {
		depth, err = strconv.Atoi(raw)
		if err != nil || depth < 0 || depth >= spyGitMaxDepth {
			fmt.Fprintf(os.Stderr, "spy git: invalid nesting depth %q\n", raw)
			os.Exit(127)
		}
	}
	if logPath := os.Getenv(envSpyGitLog); logPath != "" && slices.Contains(os.Args[1:], "ls-remote") {
		f, err := os.OpenFile(logPath, os.O_CREATE|os.O_APPEND|os.O_WRONLY, 0o600)
		if err != nil {
			fmt.Fprintf(os.Stderr, "spy git: open log: %v\n", err)
			os.Exit(127)
		}
		_, writeErr := f.WriteString(strings.Join(os.Args[1:], " ") + "\n")
		closeErr := f.Close()
		if err := errors.Join(writeErr, closeErr); err != nil {
			fmt.Fprintf(os.Stderr, "spy git: write log: %v\n", err)
			os.Exit(127)
		}
	}
	cmd := exec.Command(realGit, os.Args[1:]...)
	cmd.Stdin = os.Stdin
	cmd.Stdout = os.Stdout
	cmd.Stderr = os.Stderr
	env := make([]string, 0, len(os.Environ())+1)
	for _, kv := range os.Environ() {
		name, _, _ := strings.Cut(kv, "=")
		switch strings.ToUpper(name) {
		case envSpyGitFail, envSpyGitReal, envSpyGitLog, envSpyGitDepth:
			continue
		}
		env = append(env, kv)
	}
	cmd.Env = append(env, envSpyGitDepth+"="+strconv.Itoa(depth+1))
	if err := cmd.Run(); err != nil {
		var exitErr *exec.ExitError
		if errors.As(err, &exitErr) {
			os.Exit(exitErr.ExitCode())
		}
		fmt.Fprintf(os.Stderr, "spy git: %v\n", err)
		os.Exit(127)
	}
	os.Exit(0)
}

func writeSpyGit(t *testing.T, dir string) {
	t.Helper()
	self, err := os.Executable()
	testassert.NoErr(t, err)
	name := "git"
	if runtime.GOOS == "windows" {
		name = "git.exe"
	}
	data, err := os.ReadFile(self)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(filepath.Join(dir, name), data, 0o700))
}

func TestIntegrationGuardsLazyShortCircuiting(t *testing.T) {
	emptyBin := t.TempDir()
	writeSpyGit(t, emptyBin)
	origPath := os.Getenv("PATH")

	t.Run("adoptAutoMerge short-circuits before git rev-parse", func(t *testing.T) {
		t.Setenv("PATH", emptyBin)
		t.Setenv(envSpyGitFail, "1")
		sess := &Session{}
		req := &api.IntegrationRequest{ExpectedTarget: "t1", Commit: "c1"}
		carried := &api.IntegrationRequest{ExecutionID: "old", ExpectedTarget: "t2", Commit: "c1", ViaCommit: "m1"}
		adopted, err := sess.adoptAutoMerge(t.Context(), t.TempDir(), nil, carried, req, "c1")
		testassert.False(t, err != nil || adopted, "target mismatch must short-circuit without calling git: adopted=%v err=%v", adopted, err)
		adopted, err = sess.adoptAutoMerge(t.Context(), t.TempDir(), nil, nil, req, "c1")
		testassert.False(t, err != nil || adopted, "nil carried must short-circuit without calling git: adopted=%v err=%v", adopted, err)
	})

	t.Run("integrationMoved short-circuits before integrationTarget on transport error", func(t *testing.T) {
		t.Setenv("PATH", emptyBin)
		t.Setenv(envSpyGitFail, "1")
		sess := &Session{}
		attempt := &integrationAttempt{Request: api.IntegrationRequest{TargetRef: "refs/heads/v2", ExpectedTarget: "t1"}}
		moved, err := sess.integrationMoved(t.Context(), t.TempDir(), attempt, errors.New("connection reset"))
		testassert.False(t, err != nil || moved, "transport error must short-circuit without calling git: moved=%v err=%v", moved, err)
	})

	t.Run("confirmObserve short-circuits before re-observing when not contained", func(t *testing.T) {
		t.Setenv("PATH", origPath)
		dir := t.TempDir()
		runTestGit(t, dir, "init", "-q", "-b", "v2")
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "a.txt"), []byte("base\n"), 0o600))
		runTestGit(t, dir, "add", "a.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "base")
		base := runTestGit(t, dir, "rev-parse", "HEAD")

		runTestGit(t, dir, "checkout", "-q", "-b", "feature")
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "b.txt"), []byte("feat\n"), 0o600))
		runTestGit(t, dir, "add", "b.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "feat")
		feat := runTestGit(t, dir, "rev-parse", "HEAD")
		runTestGit(t, dir, "checkout", "-q", "v2")

		bare := t.TempDir()
		runTestGit(t, bare, "init", "-q", "--bare")
		runTestGit(t, dir, "remote", "add", "origin", bare)
		runTestGit(t, dir, "push", "-q", "origin", "refs/heads/v2:refs/heads/v2")

		realGit, err := exec.LookPath("git")
		testassert.NoErr(t, err)
		spyBin := t.TempDir()
		writeSpyGit(t, spyBin)
		lsRemoteLog := filepath.Join(t.TempDir(), "ls-remote.log")
		t.Setenv(envSpyGitReal, realGit)
		t.Setenv(envSpyGitLog, lsRemoteLog)
		t.Setenv("GORACE", os.Getenv("GORACE")+" atexit_sleep_ms=0")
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
		sess := &Session{Project: fakeProj, Info: api.Project{Remote: bare}}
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
		testassert.ErrContains(t, err, "unresolved", "confirm without containment must fail with recovery_required")
		testassert.Eq(

			t, obsCalls, 1, "expected exactly 1 IntegrationObservation call (lazy short-circuit),")
		rawLS := []byte(testkit.ReadFile(t, lsRemoteLog))
		lsCalls := len(strings.Split(strings.TrimSpace(string(rawLS)), "\n"))
		testassert.Eq(t, lsCalls, 1, "expected exactly 1 git ls-remote call (lazy short-circuit), got %d: %q", lsCalls, string(rawLS))
		foundShortCircuit := false
		for _, ev := range guardEvents {
			if co, ok := ev.(integrationclientguards.ConfirmObserve); ok && !co.Contains {
				foundShortCircuit = true
			}
		}
		testassert.True(t, foundShortCircuit, "expected ConfirmObserve{Contains:false} guard evaluation, saw %+v", guardEvents)
	})

	t.Run("findReplay and verifyReplay negative controls and lazy short-circuit", func(t *testing.T) {
		t.Setenv("PATH", origPath)
		dir := t.TempDir()
		runTestGit(t, dir, "init", "-q", "-b", "v2")
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "base.txt"), []byte("base\n"), 0o600))
		runTestGit(t, dir, "add", "base.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "base")
		base := runTestGit(t, dir, "rev-parse", "HEAD")

		runTestGit(t, dir, "checkout", "-q", "-b", "side", base)
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "s.txt"), []byte("side\n"), 0o600))
		runTestGit(t, dir, "add", "s.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "side")
		side := runTestGit(t, dir, "rev-parse", "HEAD")

		runTestGit(t, dir, "checkout", "-q", "v2")
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "m.txt"), []byte("main\n"), 0o600))
		runTestGit(t, dir, "add", "m.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "main")
		mainCommit := runTestGit(t, dir, "rev-parse", "HEAD")
		runTestGit(t, dir, "merge", "-q", "--no-edit", side)
		merged := runTestGit(t, dir, "rev-parse", "HEAD")

		runTestGit(t, dir, "checkout", "-q", "-b", "other", base)
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "m.txt"), []byte("different\n"), 0o600))
		runTestGit(t, dir, "add", "m.txt")
		runTestGit(t, dir, "commit", "-q", "-m", "different")
		otherCommit := runTestGit(t, dir, "rev-parse", "HEAD")

		bare := t.TempDir()
		runTestGit(t, bare, "init", "-q", "--bare")
		runTestGit(t, dir, "remote", "add", "origin", bare)
		runTestGit(t, dir, "push", "-q", "origin", "v2", "other")

		sess := &Session{Info: api.Project{Remote: bare}}

		rep, err := sess.findReplay(t.Context(), dir, base, merged, otherCommit)
		testassert.False(t, err != nil || rep != nil, "merge in review range must return nil replay: rep=%+v err=%v", rep, err)

		rep, err = sess.findReplay(t.Context(), dir, base, base, otherCommit)
		testassert.False(t, err != nil || rep != nil, "empty review range must return nil replay: rep=%+v err=%v", rep, err)

		for _, tc := range []struct {
			name   string
			replay api.IntegrationReplay
		}{
			{"empty review range", api.IntegrationReplay{ReviewBase: base, ReviewTarget: base, ReplayBase: base, ReplayTarget: otherCommit}},
			{"merge in review range", api.IntegrationReplay{ReviewBase: base, ReviewTarget: merged, ReplayBase: base, ReplayTarget: otherCommit}},
			{"non-equal patch", api.IntegrationReplay{ReviewBase: base, ReviewTarget: mainCommit, ReplayBase: base, ReplayTarget: otherCommit}},
		} {
			testassert.ErrContains(t, sess.verifyReplay(t.Context(), dir, tc.replay), "unresolved", "verifyReplay(%s) must return recovery_required", tc.name)
		}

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
		testassert.False(t, err != nil || rep != nil, "over-limit review range must return nil replay: rep=%+v err=%v", rep, err)
		sawRangeOverLimit := false
		for _, g := range overGuards {
			if rr, ok := g.Event.(integrationclientguards.ReplayRangeOk); ok && !rr.RevWithinMax && !g.Accepted {
				sawRangeOverLimit = true
			}
		}
		testassert.True(t, sawRangeOverLimit, "expected ReplayRangeOk{RevWithinMax:false} rejection, saw %+v", overGuards)
		overGuards = nil
		err = sess.verifyReplay(t.Context(), dir, api.IntegrationReplay{
			ReviewBase: base, ReviewTarget: overTip, ReplayBase: base, ReplayTarget: otherCommit,
		})
		testassert.ErrContains(t, err, "unresolved", "over-limit verifyReplay must return recovery_required")
		sawVerifyOverLimit := false
		for _, g := range overGuards {
			if vr, ok := g.Event.(integrationclientguards.VerifyReplayOk); ok && !vr.RevWithinMax && !g.Accepted {
				sawVerifyOverLimit = true
			}
		}
		testassert.True(t, sawVerifyOverLimit, "expected VerifyReplayOk{RevWithinMax:false} rejection, saw %+v", overGuards)
	})
}

type countingObservationProject struct {
	ProjectService
	onObs func() (api.IntegrationObservation, error)
}

func (c *countingObservationProject) IntegrationObservation(_ context.Context, _ string) (api.IntegrationObservation, error) {
	return c.onObs()
}

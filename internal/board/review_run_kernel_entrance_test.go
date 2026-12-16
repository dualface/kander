package board

import (
	"errors"
	"os"
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/reviewrun"
	"github.com/dualface/kander/v2/internal/testassert"
)

func runStates(t *testing.T, root, runID string, ids []string) map[string]reviewrun.State {
	t.Helper()
	run, exists, err := LookupReviewRun(root, runID)
	testassert.NoErr(t, err)

	states := map[string]reviewrun.State{}
	err = WithTransaction(root, reviewScope(nil, true), func(tx *Transaction) error {
		for _, id := range ids {
			st := projectReviewRun(run, exists, id)
			if exists {
				var e error
				if st, e = projectReviewArtifacts(tx, runID, st); e != nil {
					return e
				}
			}
			states[id] = st
		}
		return nil
	})
	testassert.NoErr(t, err)

	return states
}

func refineRun(t *testing.T, root, runID string, ids []string, events map[string]reviewrun.Event, action func() error) {
	t.Helper()
	before := runStates(t, root, runID, ids)
	testassert.NoErr(t, action())

	after := runStates(t, root, runID, ids)
	for _, id := range ids {
		want, ok := reviewrun.Step(before[id], events[id], reviewrun.Params{})
		testassert.True(t, ok, "%s: the kernel refuses %+v on %+v", id, events[id], before[id])
		testassert.Eq(t, after[id], want, "%s: projection after %+v, kernel step %+v", id, after[id], want)
	}
}

func refuseRun(t *testing.T, root, runID string, ids []string, event reviewrun.Event, action func() error) {
	t.Helper()
	before := runStates(t, root, runID, ids)
	testassert.Err(t, action(), "the entrance accepted a request the kernel refuses")

	for _, id := range ids {
		if next, ok := reviewrun.Step(before[id], event, reviewrun.Params{}); ok || next != before[id] {
			t.Fatalf("%s: the kernel accepts %+v on %+v", id, event, before[id])
		}
	}
	testassert.DeepEq(t, runStates(t, root, runID, ids), before, "a refused entrance changed the run")
}

func allMembers(ids []string, e reviewrun.Event) map[string]reviewrun.Event {
	events := map[string]reviewrun.Event{}
	for _, id := range ids {
		events[id] = e
	}
	return events
}

func okFinalize() reviewrun.Finalize {
	return reviewrun.Finalize{Launch: reviewrun.LaunchStarted, Exec: reviewrun.ExecOk, ExitZero: true, ReportOk: true, Complete: true, SameInput: true}
}

func TestReviewRunEntrancesRefineKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{gateCard(t, root, "run-kernel-a"), gateCard(t, root, "run-kernel-b")}
	gatePlan(t, root, ids, archiveRequirements())
	input := archiveInput(ids, "kernel-run", "PMQA")
	prepare := func(in ReviewInput, files map[string][]byte) func() error {
		return func() error { _, _, err := PrepareReviewRun(root, in, nil, nil, files, "test"); return err }
	}
	refineRun(t, root, "kernel-run", ids, allMembers(ids, reviewrun.Create{Ids: true, Cards: true, Batch: true, Role: true}), prepare(input, archiveOriginals()))

	retry := reviewrun.Retry{Ids: true, Cards: true, SameInput: true, BatchKnown: true, ReqOk: true}
	refineRun(t, root, "kernel-run", ids, allMembers(ids, retry), prepare(input, archiveOriginals()))
	changed := input
	changed.Commit = archiveInput(nil, "", "").Base
	retry.SameInput = false
	refuseRun(t, root, "kernel-run", ids, retry, prepare(changed, archiveOriginals()))

	store := func(data string) func() error {
		return func() error { return StoreReviewArtifact(root, "kernel-run", "prompt.txt", []byte(data)) }
	}
	refineRun(t, root, "kernel-run", ids, allMembers(ids, reviewrun.StorePrompt{Same: false}), store("prompt"))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, reviewrun.StorePrompt{Same: true}), store("prompt"))
	refuseRun(t, root, "kernel-run", ids, reviewrun.StorePrompt{Same: false}, store("other"))
	storeNamed := func(name, data string) func() error {
		return func() error { return StoreReviewArtifact(root, "kernel-run", name, []byte(data)) }
	}
	refineRun(t, root, "kernel-run", ids, allMembers(ids, reviewrun.StoreContract{Same: false}), storeNamed("review-contract.md", "contract"))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, reviewrun.StoreContract{Same: true}), storeNamed("review-contract.md", "contract"))
	refuseRun(t, root, "kernel-run", ids, reviewrun.StoreContract{Same: false}, storeNamed("review-contract.md", "other"))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, reviewrun.StoreEvidence{Same: false}), storeNamed("evidence.txt", "evidence"))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, reviewrun.StoreEvidence{Same: true}), storeNamed("evidence.txt", "evidence"))
	refuseRun(t, root, "kernel-run", ids, reviewrun.StoreEvidence{Same: false}, storeNamed("evidence.txt", "other"))

	update := func(phase, launch string) func() error {
		return func() error {
			run, err := ReadReviewRun(root, "kernel-run")
			if err != nil {
				return err
			}
			run.Phase, run.LaunchStatus = phase, launch
			return UpdateReviewRun(root, run)
		}
	}
	step := func(p reviewrun.Phase, l reviewrun.Launch) reviewrun.Update {
		return reviewrun.Update{ToPhase: p, Launch: l, Exec: reviewrun.ExecIncomplete, ExitZero: true, SameInput: true}
	}
	refineRun(t, root, "kernel-run", ids, allMembers(ids, step(reviewrun.PhaseLaunching, reviewrun.LaunchUnknown)), update("launching", "unknown"))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, step(reviewrun.PhaseRunning, reviewrun.LaunchStarted)), update("running", "started"))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, step(reviewrun.PhaseCollecting, reviewrun.LaunchStarted)), update("collecting", "started"))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, step(reviewrun.PhaseCleaning, reviewrun.LaunchStarted)), update("cleaning", "started"))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, step(reviewrun.PhasePrepared, reviewrun.LaunchNotStarted)), update("prepared", "not_started"))
	refuseRun(t, root, "kernel-run", ids, step(reviewrun.PhaseOther, reviewrun.LaunchOther), update("bogus", "bogus"))
	refuseRun(t, root, "kernel-run", ids, step(reviewrun.PhaseFinalized, reviewrun.LaunchStarted), update("finalized", "started"))
	refuseRun(t, root, "kernel-run", ids, step(reviewrun.PhaseOther, reviewrun.LaunchNotStarted), update("", "not_started"))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, step(reviewrun.PhaseRunning, reviewrun.LaunchStarted)), update("running", "started"))
	refuseRun(t, root, "kernel-run", ids, reviewrun.StorePrompt{Same: true}, store("prompt"))

	finalize := func(report string, mutate func(*ReviewRun)) func() error {
		return func() error {
			run, err := ReadReviewRun(root, "kernel-run")
			if err != nil {
				return err
			}
			run.LaunchStatus, run.ExecutionStatus, run.ExitCode = "started", "ok", 0
			if mutate != nil {
				mutate(&run)
			}
			_, err = FinalizeReviewRun(root, run, []byte(report))
			return err
		}
	}
	noReport := okFinalize()
	noReport.ReportOk = false
	refuseRun(t, root, "kernel-run", ids, noReport, finalize("", nil))
	notStarted := okFinalize()
	notStarted.Launch = reviewrun.LaunchNotStarted
	refuseRun(t, root, "kernel-run", ids, notStarted, finalize("report", func(r *ReviewRun) { r.LaunchStatus = "not_started" }))
	noReason := reviewrun.Finalize{Launch: reviewrun.LaunchStarted, Exec: reviewrun.ExecFailed, ReportOk: true, Complete: true, SameInput: true}
	refuseRun(t, root, "kernel-run", ids, noReason, finalize("report", func(r *ReviewRun) { r.ExecutionStatus, r.ExitCode = "failed", 1 }))
	refineRun(t, root, "kernel-run", ids, allMembers(ids, okFinalize()), finalize("PASS\n", nil))

	frozen := step(reviewrun.PhaseRunning, reviewrun.LaunchStarted)
	refuseRun(t, root, "kernel-run", ids, frozen, update("running", "started"))
	refuseRun(t, root, "kernel-run", ids, okFinalize(), finalize("PASS\n", nil))
}

func TestReviewRunStructuredReportFailureRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{gateCard(t, root, "run-kernel-bad")}
	gatePlan(t, root, ids, archiveRequirements())
	input := archiveInput(ids, "bad-run", "PMQA")
	input.FindingsSchema = 1
	testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, input, nil, nil, archiveOriginals(), "test")))

	invalid := okFinalize()
	invalid.Invalid = true
	refineRun(t, root, "bad-run", ids, allMembers(ids, invalid), func() error {
		run, err := ReadReviewRun(root, "bad-run")
		if err != nil {
			return err
		}
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		run, err = FinalizeReviewRun(root, run, []byte("not a structured report"))
		testassert.False(t, err == nil && (run.ExecutionStatus != "failed" || run.ExitCode != 1), "%+v", run)

		return err
	})
}

func TestReviewRunPublicationRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{gateCard(t, root, "pub-kernel-stays"), gateCard(t, root, "pub-kernel-leaves")}
	gatePlan(t, root, ids, archiveRequirements())
	testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, archiveInput(ids, "pub-kernel", "PMQA"), nil, nil, archiveOriginals(), "test")))

	stageFacts := reviewrun.Stage{SameInput: true, GroupOk: true, MemberOk: true, Integrity: true}
	refuseRun(t, root, "pub-kernel", ids, stageFacts, func() error {
		_, _, err := PublishReviewRun(root, "pub-kernel")
		return err
	})
	refuseRun(t, root, "pub-kernel", ids, stageFacts, func() error {
		_, err := PublishReviewRunAtomic(root, "pub-kernel")
		return err
	})
	run, err := ReadReviewRun(root, "pub-kernel")
	testassert.NoErr(t, err)

	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	testassert.NoErr(t, testassert.ErrOf(FinalizeReviewRun(root, run, structuredReport(emptyFindings()))))

	deadEndExit(t, root, ids[1], "archived")
	events := map[string]reviewrun.Event{ids[0]: stageFacts, ids[1]: reviewrun.Skip{SameInput: true, GroupOk: true, Excluded: true}}

	refineRun(t, root, "pub-kernel", ids, events, func() error {
		_, failures, err := PublishReviewRun(root, "pub-kernel")
		testassert.False(t, len(failures) > 0, failures)

		return err
	})
	states := runStates(t, root, "pub-kernel", ids)
	testassert.False(t, !states[ids[0]].Published || states[ids[0]].Skipped || !states[ids[1]].Published || !states[ids[1]].Skipped, "%+v", states)

	again := map[string]reviewrun.Event{ids[0]: reviewrun.Verify{SameInput: true, GroupOk: true, Integrity: true, Verified: true}, ids[1]: reviewrun.PassSkipped{SameInput: true, GroupOk: true}}

	refineRun(t, root, "pub-kernel", ids, again, func() error {
		_, failures, err := PublishReviewRun(root, "pub-kernel")
		testassert.False(t, len(failures) > 0, failures)

		return err
	})
	refineRun(t, root, "pub-kernel", ids, again, func() error {
		_, err := PublishReviewRunAtomic(root, "pub-kernel")
		return err
	})
	testassert.NoErr(t, ReviewPublicationComplete(root, "pub-kernel"))
}

func TestReviewRunAtomicPublicationRefinesKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{gateCard(t, root, "atomic-kernel-stays"), gateCard(t, root, "atomic-kernel-leaves")}
	gatePlan(t, root, ids, archiveRequirements())
	testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, archiveInput(ids, "atomic-kernel", "PMQA"), nil, nil, archiveOriginals(), "test")))

	run, err := ReadReviewRun(root, "atomic-kernel")
	testassert.NoErr(t, err)

	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	testassert.NoErr(t, testassert.ErrOf(FinalizeReviewRun(root, run, structuredReport(emptyFindings()))))

	deadEndExit(t, root, ids[1], "archived")
	events := map[string]reviewrun.Event{ids[0]: reviewrun.Stage{SameInput: true, GroupOk: true, MemberOk: true, Integrity: true}, ids[1]: reviewrun.Skip{SameInput: true, GroupOk: true, Excluded: true}}

	refineRun(t, root, "atomic-kernel", ids, events, func() error {
		_, err := PublishReviewRunAtomic(root, "atomic-kernel")
		return err
	})
	testassert.NoErr(t, ReviewPublicationComplete(root, "atomic-kernel"))
}

func TestFinalizeUploadedReviewAndOriginalsRefineKernel(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{gateCard(t, root, "upload-kernel")}
	gatePlan(t, root, ids, archiveRequirements())
	testassert.NoErr(t, testassert.ErrOf3(PrepareReviewRun(root, archiveInput(ids, "upload-kernel", "PMQA"), nil, nil, archiveOriginals(), "test")))

	read := func() error { _, err := ReadReviewOriginal(root, "upload-kernel", "report.md"); return err }

	before := runStates(t, root, "upload-kernel", ids)
	if err := read(); err == nil || !strings.Contains(err.Error(), "run not finalized") || errors.Is(err, os.ErrNotExist) {
		t.Fatalf("an original of a run that is not finalized: %v", err)
	}
	testassert.False(t, reviewrun.Final(before[ids[0]], reviewrun.Params{}), "the kernel reads the originals of a run that is not finalized")
	testassert.DeepEq(t, runStates(t, root, "upload-kernel", ids), before, "a refused read changed the run")

	files := map[string][]byte{"output.raw": []byte("raw"), "stdout.log": []byte("out"), "error.log": []byte("err")}
	upload := func() error {
		run, err := ReadReviewRun(root, "upload-kernel")
		if err != nil {
			return err
		}
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		_, err = FinalizeUploadedReview(root, run, []byte("PASS\n"), files)
		return err
	}
	refineRun(t, root, "upload-kernel", ids, allMembers(ids, okFinalize()), upload)
	refuseRun(t, root, "upload-kernel", ids, okFinalize(), upload)
	testassert.NoErr(t, read())
	testassert.True(t, reviewrun.Final(runStates(t, root, "upload-kernel", ids)[ids[0]], reviewrun.Params{}), "the kernel refuses to read the originals of a finalized run")
}

func TestReviewRunEntrancesRefuseForgedProtectedFields(t *testing.T) {
	t.Parallel()
	root := memBoard(t)
	ids := []string{gateCard(t, root, "run-kernel-forged")}
	gatePlan(t, root, ids, archiveRequirements())
	initial, _, err := PrepareReviewRun(root, archiveInput(ids, "forged-run", "PMQA"), nil, nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)

	assertUnchanged := func(label string, beforeStates map[string]reviewrun.State, beforeRun ReviewRun) {
		t.Helper()
		got, err := ReadReviewRun(root, "forged-run")
		testassert.NoErr(t, err, "%s: read run", label)
		testassert.DeepEq(t, got, beforeRun, "%s: persisted run changed:\n got: %+v\nwant: %+v", label, got, beforeRun)

		if afterStates := runStates(t, root, "forged-run", ids); !reflect.DeepEqual(afterStates, beforeStates) {
			t.Fatalf("%s: projection changed: %+v -> %+v", label, beforeStates, afterStates)
		}
	}

	updateMutations := []struct {
		name   string
		mutate func(*ReviewRun)
	}{
		{name: "published", mutate: func(r *ReviewRun) { r.Published = map[string]bool{ids[0]: true} }},
		{name: "skipped_members", mutate: func(r *ReviewRun) { r.SkippedMembers = []string{ids[0]} }},
		{name: "member_cycles_nil", mutate: func(r *ReviewRun) { r.MemberCycles = nil }},
		{name: "member_cycles_altered", mutate: func(r *ReviewRun) { r.MemberCycles = map[string]string{ids[0]: "forged-cycle"} }},
		{name: "abandonment", mutate: func(r *ReviewRun) {
			r.Abandonment = &ReviewAbandonment{Decision: "dec-1", Reason: "forged", AbandonedAt: r.CreatedAt}
		}},
		{name: "hashes", mutate: func(r *ReviewRun) { r.Hashes = map[string]string{"report.md": "forged"} }},
		{name: "schema", mutate: func(r *ReviewRun) { r.Schema = 2 }},
		{name: "kander_version", mutate: func(r *ReviewRun) { r.KanderVersion = "forged" }},
		{name: "semantic_status", mutate: func(r *ReviewRun) { r.SemanticStatus = "pass" }},
		{name: "created_at", mutate: func(r *ReviewRun) { r.CreatedAt = "2020-01-01T00:00:00Z" }},
		{name: "finished_at", mutate: func(r *ReviewRun) { r.FinishedAt = "2020-01-01T00:00:01Z" }},
		{name: "duration_ms", mutate: func(r *ReviewRun) { r.DurationMS = 42 }},
		{name: "phase_finalized", mutate: func(r *ReviewRun) { r.Phase = "finalized" }},
		{name: "phase_unknown", mutate: func(r *ReviewRun) { r.Phase = "bogus" }},
	}
	for _, tc := range updateMutations {
		t.Run("update/"+tc.name, func(t *testing.T) {
			beforeRun, err := ReadReviewRun(root, "forged-run")
			testassert.NoErr(t, err)

			beforeStates := runStates(t, root, "forged-run", ids)
			candidate := beforeRun
			candidate.Phase, candidate.LaunchStatus = "launching", "unknown"
			tc.mutate(&candidate)
			testassert.Err(t, UpdateReviewRun(root, candidate), "UpdateReviewRun accepted forged %s", tc.name)

			assertUnchanged("update/"+tc.name, beforeStates, beforeRun)
		})
	}

	finalizeMutations := []struct {
		name   string
		mutate func(*ReviewRun)
	}{
		{name: "published", mutate: func(r *ReviewRun) { r.Published = map[string]bool{ids[0]: true} }},
		{name: "skipped_members", mutate: func(r *ReviewRun) { r.SkippedMembers = []string{ids[0]} }},
		{name: "member_cycles_nil", mutate: func(r *ReviewRun) { r.MemberCycles = nil }},
		{name: "member_cycles_altered", mutate: func(r *ReviewRun) { r.MemberCycles = map[string]string{ids[0]: "forged-cycle"} }},
		{name: "abandonment", mutate: func(r *ReviewRun) {
			r.Abandonment = &ReviewAbandonment{Decision: "dec-1", Reason: "forged", AbandonedAt: r.CreatedAt}
		}},
		{name: "schema", mutate: func(r *ReviewRun) { r.Schema = 2 }},
		{name: "kander_version", mutate: func(r *ReviewRun) { r.KanderVersion = "forged" }},
		{name: "semantic_status", mutate: func(r *ReviewRun) { r.SemanticStatus = "pass" }},
		{name: "created_at", mutate: func(r *ReviewRun) { r.CreatedAt = "2020-01-01T00:00:00Z" }},
	}
	for _, tc := range finalizeMutations {
		t.Run("finalize/"+tc.name, func(t *testing.T) {
			beforeRun, err := ReadReviewRun(root, "forged-run")
			testassert.NoErr(t, err)

			beforeStates := runStates(t, root, "forged-run", ids)
			candidate := beforeRun
			candidate.LaunchStatus, candidate.ExecutionStatus = "started", "ok"
			tc.mutate(&candidate)
			testassert.Err(t, testassert.ErrOf(FinalizeReviewRun(root, candidate, []byte("PASS\n"))), "FinalizeReviewRun accepted forged %s", tc.name)

			assertUnchanged("finalize/"+tc.name, beforeStates, beforeRun)
		})
	}

	missing := initial
	missing.RunID = "nonexistent-run"
	missing.Published = map[string]bool{ids[0]: true}
	missing.LaunchStatus, missing.ExecutionStatus = "started", "ok"
	if _, err := FinalizeReviewRun(root, missing, []byte("PASS\n")); err == nil || !strings.Contains(err.Error(), "finalize conflict") {
		t.Fatalf("missing run finalize error = %v, want finalize conflict", err)
	}

	clean, err := ReadReviewRun(root, "forged-run")
	testassert.NoErr(t, err)

	clean.Phase, clean.LaunchStatus = "running", "started"
	testassert.NoErr(t, UpdateReviewRun(root, clean), "legitimate UpdateReviewRun")

	clean.ExecutionStatus = "ok"
	finalized, err := FinalizeReviewRun(root, clean, []byte("PASS\n"))
	testassert.NoErr(t, err, "legitimate FinalizeReviewRun")
	testassert.False(t, finalized.Phase != "finalized" || len(finalized.Hashes) == 0 || len(finalized.Published) != 0 || len(finalized.SkippedMembers) != 0 || finalized.Abandonment != nil || !reflect.DeepEqual(finalized.MemberCycles, initial.MemberCycles), "unexpected finalized run: %+v", finalized)
}

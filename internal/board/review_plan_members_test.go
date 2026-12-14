package board

import (
	"errors"
	"fmt"
	"os"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/reviewobligation"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
	"github.com/dualface/kander/v2/internal/testassert"
)

// membersWorld is a plan of one started group card whose only batch closed
// without a review, and a second started card of the same group with no plan.
// candidate is the card a request adds; it is the second card unless a test names
// another one. also lists further cards a request names, and before is the capture
// a refused request is compared with.
type membersWorld struct {
	root          string
	first, second string
	candidate     string
	also          []string
	plan          ReviewPlan
	before        map[string]string
}

func newMembersWorld(t *testing.T, slug string, sealed bool) *membersWorld {
	return newMembersWorldWithPrePlan(t, slug, sealed, nil)
}

func newMembersWorldWithPrePlan(t *testing.T, slug string, sealed bool, beforePlan func(root, second string)) *membersWorld {
	t.Helper()
	useEnglish(t)
	root := tempBoard(t)
	w := &membersWorld{root: root, first: gateCard(t, root, slug+"-a")}
	if beforePlan != nil {
		w.second = gateCard(t, root, slug+"-b")
		beforePlan(root, w.second)
	}
	p := ReviewPlan{Schema: 1, Sealed: sealed, PlanID: "plan-" + slug, Author: "coordinator", Basis: "fixture", CWD: "/repo", TaskIDs: []string{w.first}, Batches: []ReviewPlanBatch{
		{BatchID: "first", TaskIDs: []string{w.first}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
	}}
	var err error
	if beforePlan != nil {
		err = CreateHistoricalReviewPlan(root, p)
	} else {
		err = CreateReviewPlan(root, p)
	}
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "first", map[string]ReviewRoleConclusion{}, nil)))
	if w.second == "" {
		w.second = gateCard(t, root, slug+"-b")
	}
	w.candidate = w.second
	w.plan.PlanID = p.PlanID
	w.refresh(t)
	return w
}

func (w *membersWorld) refresh(t *testing.T) {
	t.Helper()
	w.plan = readOwedPlan(t, w.root, w.plan.PlanID)
}

func (w *membersWorld) extend(x ReviewPlanExtension) error {
	var err error
	if w.before, err = w.files(); err != nil {
		return err
	}
	x.PlanID, x.ExpectedRevision, x.Author, x.Basis = w.plan.PlanID, w.plan.Revision, "coordinator", "the second card started"
	return ExtendReviewPlan(w.root, x)
}

// edit rewrites the card text of id inside one transaction.
func (w *membersWorld) edit(t *testing.T, id string, change func(text string) (string, error)) {
	t.Helper()
	err := WithTransaction(w.root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error {
		s, err := tx.Snapshot(id)
		if err != nil {
			return err
		}
		text, err := change(s.Text)
		if err != nil {
			return err
		}
		return tx.Put(id, "spec.md", text)
	})
	testassert.NoErr(t, err)
}

func (w *membersWorld) setMetadata(t *testing.T, id, field, value string) {
	t.Helper()
	w.edit(t, id, func(text string) (string, error) { return setMetadata(text, field, value) })
}

func (w *membersWorld) relocate(t *testing.T, id, state string) {
	t.Helper()
	err := WithTransaction(w.root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error { return tx.Relocate(id, state) })
	testassert.NoErr(t, err)
}

func (w *membersWorld) writeGroup(t *testing.T, name string, value any) {
	t.Helper()
	err := WithTransaction(w.root, reviewScope(nil, false), func(tx *Transaction) error {
		return tx.PutGroup(reviewControlGroup, name, reviewJSON(value))
	})
	testassert.NoErr(t, err)
}

func (w *membersWorld) planOf(t *testing.T, id string) (planID string, exists bool) {
	t.Helper()
	err := WithTransaction(w.root, reviewScope(nil, true), func(tx *Transaction) error {
		p, ok, e := readTaskPlan(tx, id)
		planID, exists = p.PlanID, ok
		return e
	})
	testassert.NoErr(t, err)
	return planID, exists
}

func (w *membersWorld) groupFile(t *testing.T, name string) (string, bool) {
	t.Helper()
	var text string
	var ok bool
	err := WithTransaction(w.root, reviewScope(nil, true), func(tx *Transaction) error {
		raw, exists, e := tx.ReadGroup(reviewControlGroup, name)
		text, ok = string(raw), exists
		return e
	})
	testassert.NoErr(t, err)
	return text, ok
}

// absent is the capture value of a file that does not exist.
const absent = "<absent>"

// capture records the raw bytes a refused request must leave alone: the record of
// every batch of the plan, the plan copy of the first member, the card file of the
// candidate, and whether the candidate has a plan copy. extend runs it before the
// request; a test that calls the board directly runs it itself.
func (w *membersWorld) capture(t *testing.T) {
	t.Helper()
	var err error
	if w.before, err = w.files(); err != nil {
		t.Fatal(err)
	}
}

func (w *membersWorld) files() (map[string]string, error) {
	got := map[string]string{}
	cards := slices.Concat([]string{w.first, w.candidate}, w.also)
	err := WithTransaction(w.root, reviewScope(cards, true), func(tx *Transaction) error {
		for _, b := range w.plan.Batches {
			raw, exists, e := tx.ReadGroup(reviewControlGroup, reviewBatchName(b.BatchID))
			if e != nil {
				return e
			}
			got["batch record "+b.BatchID] = shownBytes(raw, exists)
		}
		files := []struct{ label, id, name string }{
			{"plan copy of the first member", w.first, "reviews/plan.json"},
			{"card file of the candidate", w.candidate, "spec.md"},
			{"plan copy of the candidate", w.candidate, "reviews/plan.json"},
		}
		for _, id := range w.also {
			files = append(files, struct{ label, id, name string }{"card file of " + id, id, "spec.md"}, struct{ label, id, name string }{"plan copy of " + id, id, "reviews/plan.json"})
		}
		for _, file := range files {
			text, e := tx.Read(file.id, file.name)
			if e != nil && !errors.Is(e, os.ErrNotExist) {
				return e
			}
			got[file.label] = shownBytes([]byte(text), e == nil)
		}
		return nil
	})
	return got, err
}

func shownBytes(raw []byte, exists bool) string {
	if !exists {
		return absent
	}
	return string(raw)
}

// differences lists, by label, what changed since capture.
func (w *membersWorld) differences(t *testing.T) []string {
	t.Helper()
	testassert.NotNil(t, w.before, "no capture before the request")
	now, err := w.files()
	testassert.NoErr(t, err)
	var changed []string
	for label, was := range w.before {
		if now[label] != was {
			changed = append(changed, label)
		}
	}
	slices.Sort(changed)
	return changed
}

// requireNoCopies fails the test when a card the request names, other than the
// first member, holds a plan copy. A copy that was there before the request and
// stayed is no difference, so the capture alone would pass it. It reads the file
// itself: only a missing file counts as no copy, whatever the content would be.
func (w *membersWorld) requireNoCopies(t *testing.T) {
	t.Helper()
	cards := slices.Concat([]string{w.candidate}, w.also)
	err := WithTransaction(w.root, reviewScope(cards, true), func(tx *Transaction) error {
		for _, id := range cards {
			if _, e := tx.Read(id, "reviews/plan.json"); !errors.Is(e, os.ErrNotExist) {
				return fmt.Errorf("%s holds a plan copy or the read failed: %v", id, e)
			}
		}
		return nil
	})
	testassert.NoErr(t, err)
}

// untouched checks that a refused request changed no plan, copy, pointer, cycle
// record, history, batch record, or candidate card file. The candidate keeps the
// plan pointer it had, if any.
func (w *membersWorld) untouched(t *testing.T, pointer string) {
	t.Helper()
	if changed := w.differences(t); len(changed) != 0 {
		t.Fatalf("a refused request changed: %v", changed)
	}
	if pointer == "" {
		w.requireNoCopies(t)
	}
	if got := readOwedPlan(t, w.root, w.plan.PlanID); reviewJSON(got) != reviewJSON(w.plan) {
		t.Fatalf("plan changed: %+v", got)
	}
	testassert.Eq(t, reviewJSON(readPlanCopy(t, w.root, w.first)), reviewJSON(w.plan), "the plan copy of the first member changed")
	if id, ok := w.planOf(t, w.candidate); id != pointer || ok != (pointer != "") {
		t.Fatalf("the plan pointer of the candidate is %q", id)
	}
	if _, ok := w.groupFile(t, "tracked-cycles/"+w.candidate+".json"); ok != (pointer != "") {
		t.Fatal("the candidate got a cycle record")
	}
	testassert.False(t, testassert.OkOf(w.groupFile(t, fmt.Sprintf("plan-history/%s/%d.json", w.plan.PlanID, w.plan.Revision+1))), "a history record was written")
}

func TestAddMembersJoinsAStartedGroupCard(t *testing.T) {
	w := newMembersWorld(t, "members-join", false)
	cycle := planCycle(transactionSnapshot(t, w.root, w.second))
	testassert.NoErr(t, w.extend(ReviewPlanExtension{AddMembers: []string{w.second, w.second}}))
	got := readOwedPlan(t, w.root, w.plan.PlanID)
	testassert.False(t, got.Revision != w.plan.Revision+1 || got.Sealed || strings.Join(got.TaskIDs, ",") != w.first+","+w.second || got.Cycles[w.second] != cycle || got.Cycles[w.first] != w.plan.Cycles[w.first], "plan: %+v", got)
	if id, ok := w.planOf(t, w.second); !ok || id != w.plan.PlanID {
		t.Fatalf("pointer %q %v", id, ok)
	}
	if text, ok := w.groupFile(t, "tracked-cycles/"+w.second+".json"); !ok || !strings.Contains(text, cycle) {
		t.Fatalf("cycle record %q %v", text, ok)
	}
	for _, id := range []string{w.first, w.second} {
		testassert.Eq(t, reviewJSON(readPlanCopy(t, w.root, id)), reviewJSON(got), "the plan copy of %s differs from the plan", id)
	}
	text, ok := w.groupFile(t, fmt.Sprintf("plan-history/%s/%d.json", got.PlanID, got.Revision))
	var history struct {
		Previous   ReviewPlan          `json:"previous"`
		Request    ReviewPlanExtension `json:"request"`
		RecordedAt string              `json:"recorded_at"`
	}
	testassert.True(t, ok, "no history record")
	testassert.NoErr(t, DecodeReviewJSON([]byte(text), &history))
	testassert.False(t, reviewJSON(history.Previous) != reviewJSON(w.plan) || strings.Join(history.Request.AddMembers, ",") != w.second, "history: %+v\nplan %+v", history, w.plan)
	if problems := CheckReviewGate(w.root, []string{w.first, w.second}); len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
}

// A new member joins the chain: the seal waits for its batch, the batch runs and
// closes under the existing rules, and the plan seals afterwards.
func TestAddMembersTakesABatchBeforeTheSeal(t *testing.T) {
	w := newMembersWorld(t, "members-batch", false)
	testassert.NoErr(t, w.extend(ReviewPlanExtension{AddMembers: []string{w.second}}))
	w.refresh(t)
	doneReady := func() bool {
		snap := snapshotKernels(t, w.root, 8, w.second)
		ready, ok := reviewobligation.DoneReady(snap.members[w.second], reviewobligation.Params{MaxBatch: snap.bound})
		testassert.True(t, ok, "doneReady is undefined for the new member")
		return ready
	}
	testassert.False(t, doneReady(), "a member with no batch is ready")
	testassert.ErrContains(t, w.extend(ReviewPlanExtension{Seal: true}), "every member assigned", "sealed with an unassigned member")
	batch := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "first", TaskIDs: []string{w.second}, Base: sha("b"), TargetCommit: sha("c"), Requirements: archiveRequirements()}
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Batch: &batch}))
	w.refresh(t)
	testassert.False(t, doneReady(), "a member is ready before its batch closes")
	closeOwedBatch(t, w.root, batch)
	testassert.True(t, doneReady(), "a member is not ready after its batch closed")
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Seal: true}))
	if problems := CheckReviewGate(w.root, []string{w.first, w.second}); len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
}

func TestAddMembersRefusals(t *testing.T) {
	stray := func(t *testing.T, root, second string) {
		in := archiveInput([]string{second}, "stray-run", "PMQA")
		in.BatchID, in.Base, in.Commit = "stray", sha("b"), sha("c")
		run, _, err := PrepareReviewRun(root, in, archiveRequirements(), nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if run, err = FinalizeReviewRun(root, run, structuredReport(emptyFindings())); err != nil {
			t.Fatal(err)
		}
		publishRun(t, root, run.RunID)
	}
	cases := []struct {
		name       string
		sealed     bool
		pointer    string
		beforePlan func(t *testing.T, root, second string)
		setup      func(t *testing.T, w *membersWorld)
		add        func(w *membersWorld) []string
		want       func(w *membersWorld) []string
	}{
		{name: "sealed plan", sealed: true, want: func(w *membersWorld) []string { return []string{w.plan.PlanID, "is sealed"} }},
		{name: "backlog", setup: func(t *testing.T, w *membersWorld) { w.relocate(t, w.second, "backlog") }, want: func(w *membersWorld) []string { return []string{w.second, "is in backlog"} }},
		{name: "todo", setup: func(t *testing.T, w *membersWorld) { w.relocate(t, w.second, "todo") }, want: func(w *membersWorld) []string { return []string{w.second, "is in todo"} }},
		{name: "done", setup: func(t *testing.T, w *membersWorld) { w.relocate(t, w.second, "done") }, want: func(w *membersWorld) []string { return []string{w.second, "is in done"} }},
		{name: "archived", setup: func(t *testing.T, w *membersWorld) { w.relocate(t, w.second, "archived") }, want: func(w *membersWorld) []string { return []string{w.second, "is in archived"} }},
		{name: "trash", setup: func(t *testing.T, w *membersWorld) { w.relocate(t, w.second, "trash") }, want: func(w *membersWorld) []string { return []string{w.second, "is in trash"} }},
		{name: "another group", setup: func(t *testing.T, w *membersWorld) {
			w.setMetadata(t, w.second, FieldTaskGroup, "20260907-other-group")
		}, want: func(w *membersWorld) []string {
			return []string{w.second, "20260907-other-group", "20260907-evidence-group"}
		}},
		{name: "no group", setup: func(t *testing.T, w *membersWorld) { w.setMetadata(t, w.second, FieldTaskGroup, "") }, want: func(w *membersWorld) []string { return []string{w.second, `task group ""`} }},
		{name: "plan of an independent card", setup: func(t *testing.T, w *membersWorld) { w.setMetadata(t, w.first, FieldTaskGroup, "") }, want: func(w *membersWorld) []string {
			return []string{w.second, "share no task group"}
		}},
		{name: "already a member", add: func(w *membersWorld) []string { return []string{w.first} }, want: func(w *membersWorld) []string { return []string{w.first, "already a member"} }},
		{name: "member of another plan", pointer: "plan-other", setup: func(t *testing.T, w *membersWorld) {
			other := ReviewPlan{Schema: 1, PlanID: "plan-other", Author: "coordinator", Basis: "fixture", CWD: "/repo", TaskIDs: []string{w.second}, Batches: []ReviewPlanBatch{
				{BatchID: "other", TaskIDs: []string{w.second}, Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
			}}
			testassert.NoErr(t, CreateHistoricalReviewPlan(w.root, other))
		}, want: func(w *membersWorld) []string { return []string{w.second, "already belongs to review plan plan-other"} }},
		{name: "member exclusion", setup: func(t *testing.T, w *membersWorld) {
			w.writeGroup(t, exclusionName(w.second), ReviewExclusion{Schema: 1, ExclusionID: "exclusion-1", TaskID: w.second})
		}, want: func(w *membersWorld) []string { return []string{w.second, "member exclusion record"} }},
		{name: "run outside the plan", beforePlan: stray, want: func(w *membersWorld) []string { return []string{w.second, "batch stray"} }},
		{name: "another report language", setup: func(t *testing.T, w *membersWorld) { w.setMetadata(t, w.second, FieldLanguage, "en") }, want: func(w *membersWorld) []string {
			return []string{w.second, "reports in en", "reports in zh-CN"}
		}},
		{name: "empty list", add: func(w *membersWorld) []string { return []string{} }, want: func(w *membersWorld) []string { return []string{"at least one task"} }},
		{name: "invalid task ID", add: func(w *membersWorld) []string { return []string{"Not A Task"} }, want: func(w *membersWorld) []string { return []string{"Not A Task"} }},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			var pre func(root, second string)
			if c.beforePlan != nil {
				pre = func(root, second string) { c.beforePlan(t, root, second) }
			}
			w := newMembersWorldWithPrePlan(t, "members-refuse", c.sealed, pre)
			if c.setup != nil {
				c.setup(t, w)
			}
			ids := []string{w.second}
			if c.add != nil {
				ids = c.add(w)
			}
			err := w.extend(ReviewPlanExtension{AddMembers: ids})
			testassert.Err(t, err, "accepted")
			for _, want := range c.want(w) {
				testassert.Contains(t, err.Error(), want, "error %q does not name %q", err, want)
			}
			w.untouched(t, c.pointer)
		})
	}
}

// One refused member refuses the whole request.
func TestAddMembersRefusesTheWholeRequest(t *testing.T) {
	w := newMembersWorld(t, "members-whole", false)
	third := gateCard(t, w.root, "members-whole-c")
	w.relocate(t, third, "todo")
	w.also = []string{third}
	err := w.extend(ReviewPlanExtension{AddMembers: []string{w.second, third}})
	testassert.False(t, err == nil || !strings.Contains(err.Error(), third+" is in todo") || strings.Contains(err.Error(), w.second+" is in"), "error: %v", err)
	w.untouched(t, "")
	testassert.False(t, testassert.OkOf(w.planOf(t, third)), "the refused member got a plan pointer")
}

func TestAddMembersIsExclusiveAndVersioned(t *testing.T) {
	w := newMembersWorld(t, "members-exclusive", false)
	batch := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "first", TaskIDs: []string{w.first}, Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()}
	others := map[string]ReviewPlanExtension{
		"batch":              {Batch: &batch},
		"seal":               {Seal: true},
		"rebind_cycles":      {RebindCycles: map[string]string{w.first: "x"}},
		"sync_targets":       {SyncTargets: map[string]string{"first": sha("c")}},
		"retarget_batches":   {RetargetBatches: map[string]ReviewBatchRetarget{"first": {PreviousBase: sha("a"), PreviousTarget: sha("b"), Base: sha("a"), Target: sha("c")}}},
		"drop_batches":       {DropBatches: []string{"first"}},
		"release_obligation": {ReleaseObligation: &ReviewObligationRelease{Kind: releaseDropped, TaskIDs: []string{w.first}}, Decision: "user"},
		"decision":           {Decision: "user"},
	}
	for name, x := range others {
		t.Run(name, func(t *testing.T) {
			x.AddMembers = []string{w.second}
			testassert.Err(t, w.extend(x), "accepted")
			w.untouched(t, "")
		})
	}
	t.Run("resolve_batch", func(t *testing.T) {
		x := ReviewPlanExtension{PlanID: w.plan.PlanID, ExpectedRevision: w.plan.Revision, Author: "coordinator", Basis: "fixture", AddMembers: []string{w.second},
			ResolveBatch: &ReviewBatchResolutionRequest{BatchID: "stray", CoveringBatchID: "first"}}
		w.capture(t)
		err := ResolveReviewBatch(w.root, x, ReviewResolutionGit{CWD: "/repo"})
		testassert.ErrContains(t, err, "excludes every other extend-plan operation")
		w.untouched(t, "")
	})
	t.Run("stale revision", func(t *testing.T) {
		w.capture(t)
		err := ExtendReviewPlan(w.root, ReviewPlanExtension{PlanID: w.plan.PlanID, ExpectedRevision: w.plan.Revision + 1, Author: "coordinator", Basis: "fixture", AddMembers: []string{w.second}})
		want := fmt.Sprintf("expected_revision is %d, but plan %s is at revision %d", w.plan.Revision+1, w.plan.PlanID, w.plan.Revision)
		testassert.ErrContains(t, err, want)
		w.untouched(t, "")
	})
}

// A request that names add_members adds its members to the authority set; one
// that does not leaves the members of the plan.
func TestReviewPlanExtensionTasks(t *testing.T) {
	p := ReviewPlan{TaskIDs: []string{"20260907-b-task"}}
	got, err := ReviewPlanExtensionTasks(p, ReviewPlanExtension{AddMembers: []string{"20260907-c-task", "20260907-a-task", "20260907-c-task.md"}})
	testassert.False(t, err != nil || strings.Join(got, ",") != "20260907-a-task,20260907-b-task,20260907-c-task", "%v %v", got, err)
	if got, err = ReviewPlanExtensionTasks(p, ReviewPlanExtension{Seal: true}); err != nil || strings.Join(got, ",") != "20260907-b-task" {
		t.Fatalf("%v %v", got, err)
	}
	testassert.Err(t, testassert.ErrOf(ReviewPlanExtensionTasks(p, ReviewPlanExtension{AddMembers: []string{"not a task"}})), "an invalid task ID was accepted")
	testassert.Err(t, testassert.ErrOf(ReviewPlanExtensionTasks(p, ReviewPlanExtension{AddMembers: []string{}})), "an empty list was accepted")
}

// add_members refines the kernels: the plan event, the members already in the
// plan keep their state, and the new member's projection is the state `create`
// reaches followed by every batch of the plan with the member in none. A refused
// request leaves every projection as it was.
func TestAddMembersRefinesKernels(t *testing.T) {
	w := newMembersWorld(t, "members-refine", false)
	tail := ReviewPlanBatch{BatchID: "tail", PreviousBatchID: "first", TaskIDs: []string{w.first}, Base: sha("b"), TargetCommit: sha("c"), Requirements: archiveRequirements()}
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Batch: &tail}))
	w.refresh(t)
	ids := []string{w.first}
	project := func(planned bool, p ReviewPlan) reviewobligation.State {
		var st reviewobligation.State
		err := WithTransaction(w.root, reviewLedgerScope([]string{w.second}, true), func(tx *Transaction) (e error) {
			st, e = projectObligation(tx, p, planned, w.second, 16)
			return e
		})
		testassert.NoErr(t, err)
		return st
	}
	beforeMember := project(false, w.plan)

	refines(t, w.root, []string{w.first, w.second}, kernelSteps{}, true, func() error {
		return ExtendReviewPlan(w.root, ReviewPlanExtension{PlanID: w.plan.PlanID, ExpectedRevision: w.plan.Revision + 1, AddMembers: []string{w.second}, Author: "coordinator", Basis: "stale"})
	})
	facts := reviewplan.AddMembers{Cas: true, Active: true, Free: true, Group: true, Language: true, CandidateClear: true, GroupFree: true, NoUnplannedRuns: true}
	refines(t, w.root, ids, kernelSteps{
		plan: extendSteps(reviewplan.Extend{AddMembers: true}, reviewplan.Admit{Cas: true}, facts),
	}, false, func() error { return w.extend(ReviewPlanExtension{AddMembers: []string{w.second}}) })

	after := readOwedPlan(t, w.root, w.plan.PlanID)
	params := reviewobligation.Params{MaxBatch: 16}
	want := beforeMember
	for _, e := range []reviewobligation.Event{
		reviewobligation.Create{},
		reviewobligation.AddBatch{Member: false, Roles: noRoles},
		reviewobligation.Close{At: 0, Current: noRoles, Covered: noRoles},
		reviewobligation.AddBatch{Member: false, Roles: pmqaRoles},
	} {
		next, ok := reviewobligation.Step(want, e, params)
		testassert.True(t, ok, "kernel refused %T: %+v", e, want)
		want = next
	}
	got := project(true, after)
	testassert.True(t, sameObligation(want, got), "projection of the new member differs from the kernel step:\nkernel     %+v\nprojection %+v", want, got)
	for _, query := range []func(reviewobligation.State, reviewobligation.Params) (bool, bool){reviewobligation.Assigned, reviewobligation.DoneReady, reviewobligation.CycleMissing, reviewobligation.CycleBatchOwed, reviewobligation.RecoveryOwed} {
		value, ok := query(got, params)
		testassert.True(t, ok, "a query is undefined for the new member: %+v", got)
		testassert.False(t, value, "a query holds for a member in no batch: %+v", got)
	}
}

// A group with a checkpoint keeps reconciling while the plan grows: the mirror of
// the new member records the plan, a batch for it, and the seal, and the board
// check passes for every member.
func TestAddMembersKeepsTheCheckpointReconcilable(t *testing.T) {
	root := tempBoard(t)
	ids := []string{recoveryMember(t, root, "join-a"), recoveryMember(t, root, "join-b")}
	slices.Sort(ids)
	c := coordinatorReconcile(t, root, coordinatorClaim(t, root, ids...))
	p := ReviewPlan{Schema: 1, PlanID: "plan-join", Author: "coordinator", Basis: "fixture", CWD: "/repo", TaskIDs: ids[:1], Batches: []ReviewPlanBatch{
		{BatchID: "join-1", TaskIDs: ids[:1], Base: sha("a"), TargetCommit: sha("b"), Requirements: noReviewRequirements()},
	}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "join-1", map[string]ReviewRoleConclusion{}, nil)))
	c = coordinatorReconcile(t, root, c)
	testassert.False(t, c.Members[ids[0]].Review == nil || c.Members[ids[1]].Review != nil, "mirrors before the addition: %+v", c.Members)
	extend := func(x ReviewPlanExtension) {
		t.Helper()
		stored := readOwedPlan(t, root, p.PlanID)
		x.PlanID, x.ExpectedRevision, x.Author, x.Basis = p.PlanID, stored.Revision, "coordinator", "the second member started"
		testassert.NoErr(t, ExtendReviewPlan(root, x))
		c = coordinatorReconcile(t, root, c)
		if blocked := c.BlockedMembers(); len(blocked) != 0 {
			t.Fatalf("blocked after %+v: %v", x, blocked)
		}
	}
	extend(ReviewPlanExtension{AddMembers: ids[1:]})
	for _, id := range ids {
		if review := c.Members[id].Review; review == nil || review.PlanID != p.PlanID {
			t.Fatalf("mirror of %s: %+v", id, review)
		}
	}
	second := ReviewPlanBatch{BatchID: "join-2", PreviousBatchID: "join-1", TaskIDs: ids[1:], Base: sha("b"), TargetCommit: sha("c"), Requirements: noReviewRequirements()}
	extend(ReviewPlanExtension{Batch: &second})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, root, "join-2", map[string]ReviewRoleConclusion{}, nil)))
	c = coordinatorReconcile(t, root, c)
	extend(ReviewPlanExtension{Seal: true})
	if review := c.Members[ids[1]].Review; !slices.Equal(review.Batches, []string{"join-2"}) {
		t.Fatalf("mirror of the new member: %+v", review)
	}
	if code, out, errs, err := CheckBoard(root, ids, false); err != nil || code != 0 {
		t.Fatalf("check: %d %s %v %v", code, out, errs, err)
	}
}

// A resolution of an unplanned batch covers the plan members of its time. A card
// with a run in that batch is not excused by it and cannot join afterwards.
func TestAddMembersRefusesARunInAResolvedBatch(t *testing.T) {
	useEnglish(t)
	s := defaultStrayBoard(t, "resolved-join")
	other := gateCard(t, s.root, "resolved-join-other")
	run := s.strayRun(t, strayRunInput(append(slices.Clone(s.ids), other), "stray-shared", "stray-shared-run"), archiveRequirements(), emptyFindings())
	s.mustResolve(t)
	x := s.request(t)
	x.ResolveBatch.BatchID = run.BatchID
	testassert.NoErr(t, s.resolve(x))
	before := s.revision(t)
	err := ExtendReviewPlan(s.root, ReviewPlanExtension{PlanID: s.plan, ExpectedRevision: before, AddMembers: []string{other}, Author: "coordinator", Basis: "fixture"})
	testassert.False(t, err == nil || !strings.Contains(err.Error(), other) || !strings.Contains(err.Error(), run.BatchID), "error: %v", err)
	if got := s.revision(t); got != before {
		t.Fatalf("revision moved to %d", got)
	}
}

// evidenceGroup is the task group of the cards of gateCard.
const evidenceGroup = "20260907-evidence-group"

// beginStart is the first half of a real start: the start metadata and the
// execution record, with the card in working and the launcher not yet confirmed.
func beginStart(t *testing.T, root string, s Snapshot) Entry {
	t.Helper()
	moved, err := BeginTaskStart(s.Entry, root, TaskStartInput{Owner: "codex", Session: "codex"})
	testassert.NoErr(t, err)
	return moved
}

// startGroupCard starts a todo card through the real start path.
func startGroupCard(t *testing.T, root string, s Snapshot) Entry {
	t.Helper()
	moved := beginStart(t, root, s)
	testassert.NoErr(t, ConfirmTaskStart(root, moved))
	l := ledgerOf(t, root, moved.TaskID)
	if kinds := chainKinds(l); l.current == nil || l.current.Status != ExecutionRunning || kinds[len(kinds)-1] != TransitionConfirm {
		t.Fatalf("the start is not confirmed: current %+v, chain %v", l.current, kinds)
	}
	return moved
}

// requireClosed fails the test unless the closure record of the batch is stored.
func requireClosed(t *testing.T, root, batch string) {
	t.Helper()
	if c, err := readClosure(root, batch); err != nil || c.BatchID != batch {
		t.Fatalf("closure of %s: %+v %v", batch, c, err)
	}
}

func (w *membersWorld) putFile(t *testing.T, id, name, text string) {
	t.Helper()
	err := WithTransaction(w.root, LockScope{Tasks: []string{id}, ExclusiveBoard: true}, func(tx *Transaction) error { return tx.Put(id, name, text) })
	testassert.NoErr(t, err)
}

// A member that starts after the plan exists and its first batch closed cannot
// join while it is in todo. After a real start it joins with the cycle the start
// wrote, takes its own batch, and the plan seals with no cycle rebind.
func TestAddMembersAfterALateStart(t *testing.T) {
	w := newMembersWorld(t, "members-late", false)
	w.relocate(t, w.second, "archived")
	late := modelTodoCard(t, w.root, "members-late-c", evidenceGroup)
	id := late.Entry.TaskID
	w.candidate = id

	err := w.extend(ReviewPlanExtension{AddMembers: []string{id}})
	testassert.False(t, err == nil || !strings.Contains(err.Error(), id) || !strings.Contains(err.Error(), "is in todo"), "error: %v", err)
	w.untouched(t, "")

	startGroupCard(t, w.root, late)
	cycle := planCycle(transactionSnapshot(t, w.root, id))
	testassert.NoErr(t, w.extend(ReviewPlanExtension{AddMembers: []string{id}}))
	w.refresh(t)
	testassert.False(t, w.plan.Cycles[id] != cycle || w.plan.Sealed || !slices.Contains(w.plan.TaskIDs, id), "plan after the addition: %+v", w.plan)
	batch := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "first", TaskIDs: []string{id}, Base: sha("b"), TargetCommit: sha("c"), Requirements: archiveRequirements()}
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Batch: &batch}))
	w.refresh(t)
	closeOwedBatch(t, w.root, batch)
	requireClosed(t, w.root, batch.BatchID)
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Seal: true}))
	w.refresh(t)
	testassert.False(t, !w.plan.Sealed || w.plan.Cycles[id] != cycle, "plan after the seal: %+v", w.plan)
	if problems := CheckReviewGate(w.root, []string{w.first, id}); len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
}

// The capture behind untouched covers each file it names: a change to any one of
// them is a difference.
func TestAddMembersCaptureSeesEachFile(t *testing.T) {
	cases := []struct {
		label  string
		tamper func(t *testing.T, w *membersWorld)
	}{
		{"batch record first", func(t *testing.T, w *membersWorld) {
			w.writeGroup(t, reviewBatchName("first"), map[string]string{"tampered": "yes"})
		}},
		{"plan copy of the first member", func(t *testing.T, w *membersWorld) { w.putFile(t, w.first, "reviews/plan.json", "{}") }},
		{"card file of the candidate", func(t *testing.T, w *membersWorld) {
			w.edit(t, w.candidate, func(text string) (string, error) { return text + "\ntampered\n", nil })
		}},
		{"plan copy of the candidate", func(t *testing.T, w *membersWorld) { w.putFile(t, w.candidate, "reviews/plan.json", "{}") }},
	}
	for _, c := range cases {
		t.Run(c.label, func(t *testing.T) {
			w := newMembersWorld(t, "members-capture", false)
			w.capture(t)
			if changed := w.differences(t); len(changed) != 0 {
				t.Fatalf("differences before any change: %v", changed)
			}
			c.tamper(t, w)
			if changed := w.differences(t); !slices.Equal(changed, []string{c.label}) {
				t.Fatalf("differences: %v", changed)
			}
		})
	}
}

// A member added while its start is unconfirmed cannot be rolled back: the
// addition publishes a plan copy into the card, so the launcher's revision is
// stale, and no other caller owns the rollback. The plan stays consistent with the
// card in working, which cannot reach the state "member rolled back to todo". The
// start finishes through unresolve and adopt, and the plan seals with no rebind.
func TestAddMembersThenStartRollback(t *testing.T) {
	w := newMembersWorld(t, "members-rollback", false)
	w.relocate(t, w.second, "archived")
	late := modelTodoCard(t, w.root, "members-rollback-c", evidenceGroup)
	id := late.Entry.TaskID
	w.candidate = id
	moved := beginStart(t, w.root, late)
	testassert.NoErr(t, w.extend(ReviewPlanExtension{AddMembers: []string{id}}), "a member with an unconfirmed start was refused")
	w.refresh(t)
	if cycle := planCycle(transactionSnapshot(t, w.root, id)); w.plan.Cycles[id] != cycle {
		t.Fatalf("cycle %q, want %q", w.plan.Cycles[id], cycle)
	}

	err := RollbackDocument(w.root, moved, late.Text, "todo")
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "expected revision") || !strings.Contains(err.Error(), "current revision"), "rollback with the launcher entry: %v", err)
	err = RollbackDocument(w.root, bound(t, w.root, id).Entry, late.Text, "todo")
	testassert.ErrContains(t, err, "start rollback binding", "rollback with a rebound entry")
	s := transactionSnapshot(t, w.root, id)
	if pointer, ok := w.planOf(t, id); s.Entry.State != "working" || !ok || pointer != w.plan.PlanID || planCycle(s) != w.plan.Cycles[id] {
		t.Fatalf("after the refused rollback: state %s, pointer %q %v, cycle %q, plan %q", s.Entry.State, pointer, ok, planCycle(s), w.plan.Cycles[id])
	}
	err = w.extend(ReviewPlanExtension{Seal: true})
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "every member assigned") || strings.Contains(err.Error(), "terminal"), "seal before the member has a batch: %v", err)
	if problems := CheckReviewGate(w.root, []string{w.first, id}); len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
	if code, out, errs, err := CheckBoard(w.root, []string{w.first, id}, false); err != nil || code != 0 {
		t.Fatalf("check: %d %s %v %v", code, out, errs, err)
	}
	testassert.NoErr(t, testassert.ErrOf(UnresolveExecution(w.root, moved, "tmux:s:w:p", "late step failed")))
	testassert.NoErr(t, testassert.ErrOf(AdoptExecution(w.root, bound(t, w.root, id), "user:adopt")))
	if kinds := chainKinds(ledgerOf(t, w.root, id)); !slices.Equal(kinds, []string{TransitionStart, TransitionUnresolve, TransitionAdopt}) {
		t.Fatalf("chain %v", kinds)
	}
	testassert.Eq(t, planCycle(transactionSnapshot(t, w.root, id)), w.plan.Cycles[id], "the adoption changed the execution cycle")
	batch := ReviewPlanBatch{BatchID: "second", PreviousBatchID: "first", TaskIDs: []string{id}, Base: sha("b"), TargetCommit: sha("c"), Requirements: archiveRequirements()}
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Batch: &batch}))
	w.refresh(t)
	closeOwedBatch(t, w.root, batch)
	requireClosed(t, w.root, batch.BatchID)
	testassert.NoErr(t, w.extend(ReviewPlanExtension{Seal: true}))
	if w.refresh(t); !w.plan.Sealed {
		t.Fatalf("plan after the seal: %+v", w.plan)
	}
	if problems := CheckReviewGate(w.root, []string{w.first, id}); len(problems) != 0 {
		t.Fatalf("%v", problems)
	}
}

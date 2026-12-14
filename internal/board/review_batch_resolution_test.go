package board

import (
	"encoding/json"
	"fmt"
	"io/fs"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/statemachine/reviewdisposition"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
	"github.com/dualface/kander/v2/internal/testassert"
)

const strayBatchID = "stray-b2"

// The commits of the blocked card: b1 ends at second, the stray batch reviews second
// to third, and the planned b3 reviews second to fourth, where the fix landed.
var (
	strayFirst  = strings.Repeat("a", 40)
	straySecond = strings.Repeat("b", 40)
	strayThird  = strings.Repeat("c", 40)
	strayFourth = strings.Repeat("d", 40)
)

type strayBoard struct {
	root    string
	ids     []string
	plan    string
	run     ReviewRun
	finding ReviewFinding
}

func strayFinding(tier string) ReviewFindings {
	f := emptyFindings()
	item := ReviewFinding{ID: "PMQA-001", Tier: tier, Text: "stale document", Evidence: "docs/x.md:1"}
	if mustFix(tier) {
		f.Findings = []ReviewFinding{item}
	} else {
		f.NonBlocking = []ReviewFinding{item}
	}
	return f
}

// withoutPlanPointer runs fn the way v1.0.0 did: requireNoStrayBatch sees no plan,
// and no public path can write a run outside the plan.
func withoutPlanPointer(t *testing.T, root string, ids []string, fn func()) {
	t.Helper()
	for _, id := range ids {
		path := control(root, "groups", reviewControlGroup, "task-plans", id+".json")
		testassert.NoErr(t, os.Rename(path, path+".moved"))
		defer func() {
			testassert.NoErr(t, os.Rename(path+".moved", path))
		}()
	}
	fn()
}

func strayRunInput(ids []string, batch, run string) ReviewInput {
	in := archiveInput(ids, run, "PMQA")
	in.BatchID, in.Base, in.Commit = batch, straySecond, strayThird
	return in
}

func (s *strayBoard) strayRun(t *testing.T, in ReviewInput, requirements map[string]string, f ReviewFindings) ReviewRun {
	t.Helper()
	var published ReviewRun
	withoutPlanPointer(t, s.root, s.ids, func() {
		run, _, err := PrepareReviewRun(s.root, in, requirements, nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if run, err = FinalizeReviewRun(s.root, run, structuredReport(f)); err != nil {
			t.Fatal(err)
		}
		published = publishRun(t, s.root, run.RunID)
	})
	return published
}

func (s *strayBoard) closeClean(t *testing.T, batch string, base, commit string, ids []string) {
	t.Helper()
	in := archiveInput(ids, batch+"-run", "PMQA")
	in.BatchID, in.Base, in.Commit = batch, base, commit
	run := gateRun(t, s.root, in, emptyFindings())
	assignGate(t, s.root, run, map[string][]string{})
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, s.root, batch, map[string]ReviewRoleConclusion{"PMQA": passRole(run)}, nil)))
}

// newStrayBoard builds the blocked card: b1 closed, the stray batch has one run with
// one finding, and b3 is planned with the same base as the stray batch.
func newStrayBoard(t *testing.T, slug string, stray, cover map[string]string, coverIDs func([]string) []string, tier string, members ...string) *strayBoard {
	t.Helper()
	s := &strayBoard{root: tempBoard(t)}
	for _, member := range members {
		s.ids = append(s.ids, gateCard(t, s.root, slug+"-"+member))
	}
	slices.Sort(s.ids)
	s.plan = "plan-" + slug
	p := ReviewPlan{Schema: 1, PlanID: s.plan, Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: s.ids, Batches: []ReviewPlanBatch{{BatchID: "b1", TaskIDs: s.ids, Base: strayFirst, TargetCommit: straySecond, Requirements: archiveRequirements()}}}
	testassert.NoErr(t, CreateReviewPlan(s.root, p))
	s.closeClean(t, "b1", strayFirst, straySecond, s.ids)
	findings := strayFinding(tier)
	s.finding = findings.all()[0]
	s.run = s.strayRun(t, strayRunInput(s.ids, strayBatchID, "stray-run"), stray, findings)
	b3 := ReviewPlanBatch{BatchID: "b3", PreviousBatchID: "b1", TaskIDs: coverIDs(s.ids), Base: straySecond, TargetCommit: strayFourth, Requirements: cover}
	testassert.NoErr(t, ExtendReviewPlan(s.root, ReviewPlanExtension{PlanID: s.plan, ExpectedRevision: s.revision(t), Batch: &b3, Author: "coordinator", Basis: "next batch"}))
	return s
}

func sameMembers(ids []string) []string { return ids }

func defaultStrayBoard(t *testing.T, slug string) *strayBoard {
	t.Helper()
	s := newStrayBoard(t, slug, archiveRequirements(), archiveRequirements(), sameMembers, "medium", "one")
	s.closeClean(t, "b3", straySecond, strayFourth, s.ids)
	return s
}

func (s *strayBoard) revision(t *testing.T) uint64 {
	t.Helper()
	p, err := ReadReviewPlan(s.root, s.plan)
	testassert.NoErr(t, err)
	return p.Revision
}

func (s *strayBoard) fixed() ReviewResolvedFinding {
	return ReviewResolvedFinding{RunID: s.run.RunID, FindingID: s.finding.ID, Status: "fixed", Basis: "fix commit updates the document", FixCommit: strayFourth, Verification: "b3 re-reviewed the fix"}
}

func (s *strayBoard) request(t *testing.T, findings ...ReviewResolvedFinding) ReviewPlanExtension {
	t.Helper()
	return ReviewPlanExtension{PlanID: s.plan, ExpectedRevision: s.revision(t), Author: "claude", Basis: "b3 reviewed the range of the stray batch", ResolveBatch: &ReviewBatchResolutionRequest{BatchID: strayBatchID, CoveringBatchID: "b3", Findings: findings}}
}

func (s *strayBoard) resolve(x ReviewPlanExtension) error {
	edges, err := ReviewBatchResolutionEdges(s.root, x)
	if err != nil {
		return err
	}
	return ResolveReviewBatch(s.root, x, ReviewResolutionGit{CWD: "/repo", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges})
}

func (s *strayBoard) mustResolve(t *testing.T) {
	t.Helper()
	s.mustResolveWith(t, s.fixed())
}

func (s *strayBoard) mustResolveWith(t *testing.T, findings ...ReviewResolvedFinding) {
	t.Helper()
	testassert.NoErr(t, s.resolve(s.request(t, findings...)))
}

func (s *strayBoard) seal(t *testing.T) {
	t.Helper()
	testassert.NoErr(t, ExtendReviewPlan(s.root, ReviewPlanExtension{PlanID: s.plan, ExpectedRevision: s.revision(t), Seal: true, Author: "coordinator", Basis: "seal"}))
}

func (s *strayBoard) planFile(t *testing.T) []byte {
	t.Helper()
	data, err := os.ReadFile(control(s.root, "groups", reviewControlGroup, "plans", s.plan+".json"))
	testassert.NoErr(t, err)
	return data
}

func (s *strayBoard) problems(id string) string {
	var text []string
	for _, problem := range CheckReviewGate(s.root, []string{id}) {
		text = append(text, problem.Message)
	}
	return strings.Join(text, "\n")
}

// strayEvidence collects every byte the resolution promises to leave alone.
func (s *strayBoard) strayEvidence(t *testing.T) map[string]string {
	t.Helper()
	files := map[string]string{}
	add := func(dir string) {
		err := filepath.WalkDir(dir, func(path string, d fs.DirEntry, err error) error {
			if err != nil || d.IsDir() {
				return err
			}
			data, err := os.ReadFile(path)
			files[path] = string(data)
			return err
		})
		testassert.NoErr(t, err)
	}
	add(control(s.root, "groups", reviewControlGroup, "runs", s.run.RunID))
	data, err := os.ReadFile(control(s.root, "groups", reviewControlGroup, "batches", strayBatchID+".json"))
	testassert.NoErr(t, err)
	files["batch"] = string(data)
	for _, id := range s.ids {
		card := transactionSnapshot(t, s.root, id)
		add(filepath.Join(card.Entry.Path, "reviews", s.run.RunID))
		indexes, err := ParseReviewIndexes(card.Text)
		testassert.NoErr(t, err)
		for _, index := range indexes {
			if index.BatchID == strayBatchID {
				files["index "+id] = fmt.Sprint(index)
			}
		}
	}
	return files
}

func TestUnresolvedStrayBatchKeepsTheGateClosed(t *testing.T) {
	s := defaultStrayBoard(t, "unresolved")
	id := s.ids[0]
	testassert.Contains(t, s.problems(id), "unplanned execution batch: "+strayBatchID, "check")
	s.seal(t)
	testassert.ErrContains(t, deadEndDone(t, s.root, id), "unplanned execution batch: "+strayBatchID, "move done")
}

func TestResolvedStrayBatchLetsTheCardFinish(t *testing.T) {
	s := defaultStrayBoard(t, "resolved")
	id := s.ids[0]
	before, err := ReadReviewPlan(s.root, s.plan)
	testassert.NoErr(t, err)
	evidence := s.strayEvidence(t)
	s.mustResolve(t)
	testassert.NotContains(t, s.problems(id), "unplanned", "check")
	progress, err := ReviewTaskProgress(s.root, id)
	testassert.False(t, err != nil || len(progress.ResolvedBatches) != 1, "progress: %+v %v", progress, err)
	testassert.DeepEq(t, progress.ResolvedBatches[0].Request.Findings, []ReviewResolvedFinding{s.fixed()}, "finding result")
	after, err := ReadReviewPlan(s.root, s.plan)
	testassert.NoErr(t, err)
	testassert.False(t, !reflect.DeepEqual(after.Batches, before.Batches) || after.Sealed != before.Sealed || after.Revision != before.Revision+1, "plan moved: %+v", after)
	testassert.DeepEq(t, s.strayEvidence(t), evidence, "stray evidence changed")
	s.seal(t)
	testassert.NoErr(t, deadEndDone(t, s.root, id))
	testassert.Eq(t, s.problems(id), "", "done card")
}

func TestResolutionRecordsHistoryAndBindsTheBatch(t *testing.T) {
	s := defaultStrayBoard(t, "history")
	s.mustResolve(t)
	revision := s.revision(t)
	data, err := os.ReadFile(control(s.root, "groups", reviewControlGroup, "plan-history", s.plan, fmt.Sprintf("%d.json", revision)))
	testassert.NoErr(t, err)
	var history struct {
		Resolution ReviewBatchResolution `json:"resolution"`
	}
	testassert.NoErr(t, json.Unmarshal(data, &history))
	r := history.Resolution
	testassert.False(t, r.Request.BatchID != strayBatchID || r.Request.CoveringBatchID != "b3" || r.Author != "claude" || r.Basis == "", "history: %+v", r)
	testassert.False(t, r.BatchRevision != 1 || !slices.Equal(r.Runs, []ReviewResolvedRun{{RunID: s.run.RunID, ReportHash: s.run.Hashes["report.md"]}}), "binding: %+v", r)
	testassert.DeepEq(t, r.Git.Edges, []ReviewGitEdge{{straySecond, straySecond}, {strayThird, strayFourth}, {strayFourth, strayFourth}}, "edges: %+v", r.Git.Edges)
	testassert.ErrContains(t, s.resolve(s.request(t, s.fixed())), config.Text("board.review_resolve_repeat", strayBatchID, s.plan), "second resolution")
}

func TestResolutionOfASealedPlanKeepsTheSeal(t *testing.T) {
	s := defaultStrayBoard(t, "sealed")
	s.seal(t)
	s.mustResolve(t)
	p, err := ReadReviewPlan(s.root, s.plan)
	testassert.NoErr(t, err)
	testassert.True(t, p.Sealed, "seal lost")
	testassert.NoErr(t, deadEndDone(t, s.root, s.ids[0]))
}

func TestResolutionRequiresProvenance(t *testing.T) {
	s := defaultStrayBoard(t, "provenance")
	before := s.planFile(t)
	for name, mutate := range map[string]func(*ReviewPlanExtension){
		"author":   func(x *ReviewPlanExtension) { x.Author = " " },
		"basis":    func(x *ReviewPlanExtension) { x.Basis = "" },
		"revision": func(x *ReviewPlanExtension) { x.ExpectedRevision = 0 },
		"stale":    func(x *ReviewPlanExtension) { x.ExpectedRevision-- },
		"seal":     func(x *ReviewPlanExtension) { x.Seal = true },
	} {
		t.Run(name, func(t *testing.T) {
			x := s.request(t, s.fixed())
			mutate(&x)
			testassert.Err(t, s.resolve(x), "accepted")
			testassert.Err(t, ResolveReviewBatch(s.root, x, ReviewResolutionGit{CWD: "/repo", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano)}), "accepted without the edges call")
			testassert.True(t, slices.Equal(s.planFile(t), before), "plan changed")
		})
	}
}

func TestResolutionWithoutVerifiedEvidenceIsRefused(t *testing.T) {
	s := defaultStrayBoard(t, "evidence")
	x := s.request(t, s.fixed())
	testassert.Err(t, ExtendReviewPlan(s.root, x), "plain extend-plan took a resolution")
	edges, err := ReviewBatchResolutionEdges(s.root, x)
	testassert.NoErr(t, err)
	now := time.Now().UTC().Format(time.RFC3339Nano)
	for name, git := range map[string]ReviewResolutionGit{
		"edges": {CWD: "/repo", VerifiedAt: now, Edges: edges[1:]},
		"cwd":   {CWD: "/other", VerifiedAt: now, Edges: edges},
		"time":  {CWD: "/repo", VerifiedAt: "soon", Edges: edges},
	} {
		if err = ResolveReviewBatch(s.root, x, git); err == nil {
			t.Fatalf("%s: accepted", name)
		}
	}
}

func TestResolutionRefusesFindingsOutsideItsRules(t *testing.T) {
	s := defaultStrayBoard(t, "findings")
	fixed := s.fixed()
	rejected := func(mutate func(*ReviewResolvedFinding)) ReviewResolvedFinding {
		f := ReviewResolvedFinding{RunID: fixed.RunID, FindingID: fixed.FindingID, Status: "rejected", Basis: "text"}
		mutate(&f)
		return f
	}
	edit := func(mutate func(*ReviewResolvedFinding)) ReviewResolvedFinding {
		f := fixed
		mutate(&f)
		return f
	}
	for name, findings := range map[string][]ReviewResolvedFinding{
		"missing":             {},
		"unknown":             {fixed, edit(func(f *ReviewResolvedFinding) { f.FindingID = "PMQA-404" })},
		"duplicate":           {fixed, fixed},
		"basis only":          {rejected(func(*ReviewResolvedFinding) {})},
		"blank decision":      {rejected(func(f *ReviewResolvedFinding) { f.Decision = "  " })},
		"no fix commit":       {edit(func(f *ReviewResolvedFinding) { f.FixCommit = "" })},
		"short fix commit":    {edit(func(f *ReviewResolvedFinding) { f.FixCommit = "9c80ecd" })},
		"no verification":     {edit(func(f *ReviewResolvedFinding) { f.Verification = "" })},
		"fix equals reviewed": {edit(func(f *ReviewResolvedFinding) { f.FixCommit = s.run.Commit })},
		"deferred must-fix":   {rejected(func(f *ReviewResolvedFinding) { f.Status, f.Decision = "deferred", "user-1" })},
		"unknown status":      {rejected(func(f *ReviewResolvedFinding) { f.Status, f.Decision = "waived", "user-1" })},
		"empty basis":         {rejected(func(f *ReviewResolvedFinding) { f.Basis, f.Decision = "", "user-1" })},
		"evidence on rejected": {rejected(func(f *ReviewResolvedFinding) {
			f.Decision, f.FixCommit = "user-1", strayFourth
		})},
	} {
		t.Run(name, func(t *testing.T) {
			testassert.Err(t, s.resolve(s.request(t, findings...)), "accepted")
		})
	}
	testassert.NoErr(t, s.resolve(s.request(t, rejected(func(f *ReviewResolvedFinding) { f.Decision = "user-1" }))), "rejected with a user decision")
}

func TestResolutionOfANonBlockingFinding(t *testing.T) {
	s := newStrayBoard(t, "low", archiveRequirements(), archiveRequirements(), sameMembers, "low", "one")
	s.closeClean(t, "b3", straySecond, strayFourth, s.ids)
	base := ReviewResolvedFinding{RunID: s.run.RunID, FindingID: s.finding.ID, Status: "accepted", Basis: "low impact"}
	testassert.Err(t, s.resolve(s.request(t, base)), "unknown status accepted")
	base.Status, base.Basis = "deferred", ""
	testassert.Err(t, s.resolve(s.request(t, base)), "empty basis accepted")
	base.Basis = "low impact"
	testassert.NoErr(t, s.resolve(s.request(t, base)))
}

func TestResolutionRefusesAnUnrelatedOrOpenBatch(t *testing.T) {
	s := newStrayBoard(t, "cover", archiveRequirements(), archiveRequirements(), sameMembers, "medium", "one")
	x := s.request(t, s.fixed())
	testassert.ErrContains(t, s.resolve(x), config.Text("board.review_resolve_cover_open", "b3"), "open cover")
	x.ResolveBatch.CoveringBatchID = "foreign"
	testassert.ErrContains(t, s.resolve(x), config.Text("board.review_resolve_cover_unknown", "foreign", s.plan), "foreign cover")
	x.ResolveBatch.BatchID = "b1"
	testassert.ErrContains(t, s.resolve(x), config.Text("board.review_resolve_planned", "b1", s.plan), "planned batch")
	x.ResolveBatch.BatchID = "absent"
	testassert.ErrContains(t, s.resolve(x), config.Text("board.review_resolve_missing", "absent"), "absent batch")
}

func TestResolutionRefusesAWeakerCover(t *testing.T) {
	stray := map[string]string{"PMQA": "required", "Security": "required"}
	s := newStrayBoard(t, "role", stray, archiveRequirements(), sameMembers, "medium", "one")
	s.closeClean(t, "b3", straySecond, strayFourth, s.ids)
	testassert.ErrContains(t, s.resolve(s.request(t, s.fixed())), "Security", "role")
	notApplicable := newStrayBoard(t, "not-applicable", archiveRequirements(), noReviewRequirements(), sameMembers, "medium", "one")
	testassert.NoErr(t, testassert.ErrOf(deadEndClose(t, notApplicable.root, "b3", map[string]ReviewRoleConclusion{}, nil)))
	testassert.ErrContains(t, notApplicable.resolve(notApplicable.request(t, notApplicable.fixed())), "PMQA", "all N/A cover")
}

func TestResolutionNeedsEveryRemainingMemberInTheCover(t *testing.T) {
	first := func(ids []string) []string { return ids[:1] }
	s := newStrayBoard(t, "member", archiveRequirements(), archiveRequirements(), first, "medium", "one", "two")
	s.closeClean(t, "b3", straySecond, strayFourth, s.ids[:1])
	testassert.ErrContains(t, s.resolve(s.request(t, s.fixed())), s.ids[1], "uncovered member")
	deadEndExit(t, s.root, s.ids[1], "trash")
	testassert.NoErr(t, s.resolve(s.request(t, s.fixed())), "excluded member still counted")
}

func TestResolutionRefusesABatchWithNoPlanMember(t *testing.T) {
	s := defaultStrayBoard(t, "no-member")
	other := planGroupCard(t, s.root, "foreign", "")
	in := strayRunInput([]string{other}, "foreign-batch", "foreign-run")
	run, _, err := PrepareReviewRun(s.root, in, archiveRequirements(), nil, archiveOriginals(), "test")
	testassert.NoErr(t, err)
	run.LaunchStatus, run.ExecutionStatus = "started", "ok"
	if run, err = FinalizeReviewRun(s.root, run, structuredReport(emptyFindings())); err != nil {
		t.Fatal(err)
	}
	publishRun(t, s.root, run.RunID)
	x := s.request(t)
	x.ResolveBatch.BatchID = "foreign-batch"
	testassert.ErrContains(t, s.resolve(x), config.Text("board.review_resolve_no_member", "foreign-batch", s.plan), "foreign batch")
}

func TestResolutionRefusesABatchWithNoRun(t *testing.T) {
	s := defaultStrayBoard(t, "no-run")
	p, err := ReadReviewPlan(s.root, s.plan)
	testassert.NoErr(t, err)
	empty := ReviewBatch{Schema: 1, BatchID: "empty", TaskIDs: s.ids, Base: straySecond, TargetCommit: strayThird, ReportLanguage: p.ReportLanguage, Requirements: archiveRequirements(), Revision: 1}
	testassert.NoErr(t, os.WriteFile(control(s.root, "groups", reviewControlGroup, "batches", "empty.json"), []byte(reviewJSON(empty)), 0o600))
	x := s.request(t)
	x.ResolveBatch.BatchID = "empty"
	testassert.ErrContains(t, s.resolve(x), config.Text("board.review_resolve_no_run", "empty"), "empty batch")
}

func TestResolutionWaitsForInterpretationAndPublication(t *testing.T) {
	s := defaultStrayBoard(t, "pending")
	withoutPlanPointer(t, s.root, s.ids, func() {
		in := strayRunInput(s.ids, strayBatchID, "stray-readable")
		in.FindingsSchema = FindingsSchemaReceiver
		run, _, err := PrepareReviewRun(s.root, in, nil, nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		if run, err = FinalizeReviewRun(s.root, run, []byte("readable report without the fence\n")); err != nil {
			t.Fatal(err)
		}
		publishRun(t, s.root, run.RunID)
	})
	testassert.ErrContains(t, s.resolve(s.request(t, s.fixed())), "kander review interpret", "pending interpretation")

	u := defaultStrayBoard(t, "unpublished")
	withoutPlanPointer(t, u.root, u.ids, func() {
		run, _, err := PrepareReviewRun(u.root, strayRunInput(u.ids, strayBatchID, "stray-unpublished"), nil, nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		run.LaunchStatus, run.ExecutionStatus = "started", "ok"
		testassert.NoErr(t, testassert.ErrOf(FinalizeReviewRun(u.root, run, structuredReport(emptyFindings()))))
	})
	testassert.ErrContains(t, u.resolve(u.request(t, u.fixed())), config.Text("board.review_resolve_publication", "stray-unpublished"), "unpublished run")
}

func TestResolutionIsVoidAfterTheBatchChanges(t *testing.T) {
	addRun := func(t *testing.T, s *strayBoard) {
		s.strayRun(t, strayRunInput(s.ids, strayBatchID, "stray-late"), nil, emptyFindings())
	}
	bumpRevision := func(t *testing.T, s *strayBoard) {
		path := control(s.root, "groups", reviewControlGroup, "batches", strayBatchID+".json")
		var b ReviewBatch
		data, err := os.ReadFile(path)
		testassert.NoErr(t, err)
		testassert.NoErr(t, DecodeReviewJSON(data, &b))
		b.Revision++
		testassert.NoErr(t, os.WriteFile(path, []byte(reviewJSON(b)), 0o600))
	}
	for name, change := range map[string]func(*testing.T, *strayBoard){"new run": addRun, "revision": bumpRevision} {
		t.Run(name, func(t *testing.T) {
			s := defaultStrayBoard(t, "void")
			s.mustResolve(t)
			s.seal(t)
			change(t, s)
			id := s.ids[0]
			testassert.Contains(t, s.problems(id), strayBatchID, "check")
			testassert.ErrContains(t, deadEndDone(t, s.root, id), strayBatchID, "move done")
		})
	}
}

func TestSecondStrayBatchStaysBlocked(t *testing.T) {
	s := defaultStrayBoard(t, "second")
	s.strayRun(t, strayRunInput(s.ids, "stray-b4", "stray-second"), archiveRequirements(), emptyFindings())
	s.mustResolve(t)
	s.seal(t)
	testassert.ErrContains(t, deadEndDone(t, s.root, s.ids[0]), "unplanned execution batch: stray-b4", "second stray")
}

func TestPlanInputCannotCarryAResolution(t *testing.T) {
	root := tempBoard(t)
	id := gateCard(t, root, "forged")
	p := ReviewPlan{Schema: 1, PlanID: "forged", Author: "coordinator", Basis: "fixture", CWD: "/repo", ReportLanguage: "en", TaskIDs: []string{id}, Batches: []ReviewPlanBatch{{BatchID: "batch", TaskIDs: []string{id}, Base: strayFirst, TargetCommit: straySecond, Requirements: noReviewRequirements()}}, ResolvedBatches: []ReviewBatchResolution{{Request: ReviewBatchResolutionRequest{BatchID: "stray"}}}}
	testassert.NoErr(t, CreateReviewPlan(root, p))
	stored, err := ReadReviewPlan(root, "forged")
	testassert.NoErr(t, err)
	testassert.Eq(t, len(stored.ResolvedBatches), 0, "forged resolution stored: %+v", stored.ResolvedBatches)
}

// The gate holds no lock on a batch member outside the plan, so a resolved batch
// must validate from control records alone.
func TestResolvedBatchWithAMemberOutsideThePlan(t *testing.T) {
	s := defaultStrayBoard(t, "outside")
	other := gateCard(t, s.root, "outside-other")
	run := s.strayRun(t, strayRunInput(append(slices.Clone(s.ids), other), "stray-shared", "stray-shared-run"), archiveRequirements(), emptyFindings())
	s.mustResolve(t)
	x := s.request(t)
	x.ResolveBatch.BatchID = run.BatchID
	testassert.NoErr(t, s.resolve(x))
	testassert.Eq(t, s.problems(s.ids[0]), "", "check")
}

// review progress fails on the stray batch, so a reclaim can only rebind after it.
func TestResolutionComesBeforeTheRebindOfAReclaimedCard(t *testing.T) {
	s := defaultStrayBoard(t, "reclaimed")
	id := s.ids[0]
	deadEndReclaim(t, s.root, id)
	testassert.ErrContains(t, testassert.ErrOf(ReviewTaskProgress(s.root, id)), "unplanned execution batch", "progress")
	s.mustResolve(t)
	deadEndRebind(t, s.root, id)
}

func TestArchiveCleanupRemovesTheResolutionWithThePlan(t *testing.T) {
	s := defaultStrayBoard(t, "pruned")
	id := s.ids[0]
	s.mustResolve(t)
	s.seal(t)
	testassert.NoErr(t, deadEndDone(t, s.root, id))
	deadEndExit(t, s.root, id, "archived")
	for _, path := range []string{control(s.root, "groups", reviewControlGroup, "plans", s.plan+".json"), control(s.root, "groups", reviewControlGroup, "plan-history", s.plan)} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("%s kept: %v", path, err)
		}
	}
	testassert.Eq(t, s.problems(id), "", "archived card")
}

// failedRun ends a stray run the way a runtime cleanup failure does: the reviewer
// wrote its report, and the run is failed all the same.
func (s *strayBoard) failedRun(t *testing.T, run string, report []byte) {
	t.Helper()
	withoutPlanPointer(t, s.root, s.ids, func() {
		failed, _, err := PrepareReviewRun(s.root, strayRunInput(s.ids, strayBatchID, run), nil, nil, archiveOriginals(), "test")
		testassert.NoErr(t, err)
		failed.LaunchStatus, failed.ExecutionStatus, failed.ExitCode, failed.FailureReason = "started", "failed", 2, "runtime cleanup failed"
		testassert.NoErr(t, testassert.ErrOf(FinalizeReviewRun(s.root, failed, report)))
		publishRun(t, s.root, run)
	})
}

func TestResolutionCountsTheReportOfAFailedRun(t *testing.T) {
	s := defaultStrayBoard(t, "failed-report")
	found := ReviewFindings{Findings: []ReviewFinding{{ID: "PMQA-002", Tier: "high", Text: "real defect", Evidence: "x.go:1"}}, NonBlocking: []ReviewFinding{}}
	s.failedRun(t, "stray-failed", structuredReport(found))
	testassert.ErrContains(t, s.resolve(s.request(t, s.fixed())), "stray-failed/PMQA-002", "finding of a failed run skipped")
	second := s.fixed()
	second.RunID, second.FindingID = "stray-failed", "PMQA-002"
	second.FixCommit, second.Verification = "", ""
	testassert.Err(t, s.resolve(s.request(t, s.fixed(), second)), "must-fix of a failed run closed by basis text")
	second.FixCommit, second.Verification = strayFourth, "b3 reviewed the fix"
	s.mustResolveWith(t, s.fixed(), second)
}

func TestResolutionRefusesAFailedRunItCannotRead(t *testing.T) {
	s := defaultStrayBoard(t, "failed-unreadable")
	s.failedRun(t, "stray-unreadable", []byte("half a report\n"))
	testassert.ErrContains(t, s.resolve(s.request(t, s.fixed())), config.Text("board.review_resolve_failed_report", "stray-unreadable"), "unreadable report")
}

func TestResolutionAcceptsAFailedRunWithNoReport(t *testing.T) {
	s := defaultStrayBoard(t, "failed-silent")
	s.failedRun(t, "stray-silent", nil)
	s.mustResolve(t)
	p, err := ReadReviewPlan(s.root, s.plan)
	testassert.NoErr(t, err)
	if !slices.Contains(p.ResolvedBatches[0].Runs, ReviewResolvedRun{RunID: "stray-silent"}) {
		t.Fatalf("failed run not bound: %+v", p.ResolvedBatches[0].Runs)
	}
}

// The trashed member keeps the plan, so the plan still revalidates the batch of the
// archived member, which alone would pass for settled.
func TestArchiveCleanupKeepsABatchAKeptPlanResolved(t *testing.T) {
	s := newStrayBoard(t, "kept", archiveRequirements(), archiveRequirements(), sameMembers, "medium", "one", "two")
	s.closeClean(t, "b3", straySecond, strayFourth, s.ids)
	archived, trashed := s.ids[0], s.ids[1]
	s.strayRun(t, strayRunInput([]string{archived}, "stray-solo", "solo-run"), archiveRequirements(), emptyFindings())
	s.mustResolve(t)
	solo := s.request(t)
	solo.ResolveBatch.BatchID = "stray-solo"
	testassert.NoErr(t, s.resolve(solo))
	s.seal(t)
	deadEndExit(t, s.root, trashed, "trash")
	testassert.NoErr(t, deadEndDone(t, s.root, archived))
	deadEndExit(t, s.root, archived, "archived")
	for _, path := range []string{control(s.root, "groups", reviewControlGroup, "batches", "stray-solo.json"), control(s.root, "groups", reviewControlGroup, "runs", "solo-run", "run.json"), control(s.root, "groups", reviewControlGroup, "plans", s.plan+".json")} {
		testassert.NoErr(t, testassert.ErrOf(os.Stat(path)))
	}
	testassert.Eq(t, s.problems(archived), "", "archived card")
}

// The last three gates are independent. Each refusal must preserve the
// projected plan, including the existing batch.
func TestAddMembersCandidateAndGroupGates(t *testing.T) {
	p := reviewplan.Params{MaxBatch: 2}
	before := reviewplan.Initial(p)
	before.Planned, before.Count = true, 1
	for bits := range 8 {
		ev := reviewplan.AddMembers{
			Cas: true, Active: true, Free: true, Group: true, Language: true,
			CandidateClear: bits&1 != 0, GroupFree: bits&2 != 0, NoUnplannedRuns: bits&4 != 0,
		}
		after, ok := reviewplan.Step(before, ev, p)
		testassert.False(t, ok != (bits == 7) || !samePlan(before, after), "add_members(%+v): accepted=%v, plan=%+v", ev, ok, after)
	}
}

// The remaining-peer scan must exclude every candidate, even candidates
// beyond the first one. Their own checks name the affected member.
func TestAddMembersExcludesWholeRequestFromPeerScan(t *testing.T) {
	useEnglish(t)
	const group = "20261211-candidate-clear"
	root := tempBoard(t)
	a := planGroupCard(t, root, "cc-a", group)
	b := planGroupCard(t, root, "cc-b", group)
	c := planGroupCard(t, root, "cc-c", group)
	p := simpleNAPlan("plan-cc", "batch-cc", false, sha("a"), sha("b"), a)
	testassert.NoErr(t, CreateReviewPlan(root, p))
	deadEndExit(t, root, a, "archived")
	prepareOffPlanRun(t, root, "run-cc", "batch-cc-stray", sha("a"), sha("b"), c)
	before := readOwedPlan(t, root, p.PlanID)
	add := func(ids ...string) error {
		return ExtendReviewPlan(root, ReviewPlanExtension{
			PlanID: p.PlanID, ExpectedRevision: before.Revision, AddMembers: ids,
			Author: "coordinator", Basis: "verify group scan",
		})
	}
	testassert.ErrContains(t, add(b), "unplanned group member "+c, "remaining peer did not block addition")
	if err := add(c, b); err == nil || strings.Contains(err.Error(), "unplanned group member") || !strings.Contains(err.Error(), c) || !strings.Contains(err.Error(), "batch-cc-stray") {
		t.Fatalf("second candidate was not checked independently: %v", err)
	}
	if after := readOwedPlan(t, root, p.PlanID); !reflect.DeepEqual(before, after) {
		t.Fatal("a failed addition changed the plan")
	}
}

// A report can be available without an author chain. Resolution must
// accept valid evidence without appending to a chain or undoing closure.
func TestResolutionReadOnlyChecks(t *testing.T) {
	for _, pair := range []reviewdisposition.State{{}, {Assigned: true, Chain: true, Closed: true}} {
		for _, tc := range []struct {
			event reviewdisposition.Event
			want  bool
		}{
			{reviewdisposition.ResolveReference{Known: true}, true},
			{reviewdisposition.ResolveReference{Known: true, Seen: true}, false},
			{reviewdisposition.ResolveReference{}, false},
			{reviewdisposition.ResolveDecision{Status: reviewdisposition.StatusRejected, Gate: true}, false},
			{reviewdisposition.ResolveDecision{Status: reviewdisposition.StatusRejected, Gate: true, Decision: true}, true},
			{reviewdisposition.ResolveStatus{Status: reviewdisposition.StatusDeferred, Gate: true, Basis: true}, false},
			{reviewdisposition.ResolveStatus{Status: reviewdisposition.StatusDeferred, Basis: true}, true},
			{reviewdisposition.ResolveEvidence{Status: reviewdisposition.StatusFixed, HasFix: true, ValidFix: true, HasVerification: true}, false},
			{reviewdisposition.ResolveEvidence{Status: reviewdisposition.StatusFixed, HasFix: true, ValidFix: true, HasVerification: true, Verified: true}, true},
			{reviewdisposition.ResolveEvidence{Status: reviewdisposition.StatusRejected, HasVerification: true}, false},
			{reviewdisposition.ResolveOrder{Status: reviewdisposition.StatusFixed, SameCommit: true}, false},
			{reviewdisposition.ResolveCovered{}, false},
			{reviewdisposition.ResolveCovered{Seen: true}, true},
		} {
			after, ok := stepPair(pair, tc.event)
			testassert.False(t, ok != tc.want || after != pair, "%T(%+v) accepted=%v, pair %+v -> %+v", tc.event, tc.event, ok, pair, after)
		}
	}
}

func TestResolutionWhitespaceDoesNotSupplyEvidence(t *testing.T) {
	s := defaultStrayBoard(t, "resolution-fields")
	before := s.revision(t)
	f := s.fixed()
	f.Verification = " \t"
	testassert.Err(t, s.resolve(s.request(t, f)), "accepted a blank verification")
	f.Status, f.FixCommit, f.Decision = "rejected", "", "user-1"
	testassert.Err(t, s.resolve(s.request(t, f)), "ignored a present verification on rejection")
	testassert.Eq(t, s.revision(t), before, "failed resolutions changed the plan")
	f.Verification = ""
	s.mustResolveWith(t, f)
}

func TestReviewRoleFixedRecordsUsesLatestSuccessfulRoleRecords(t *testing.T) {
	old := ReviewDisposition{RecordID: "old", FindingID: "M-1", TaskID: "task-a", Status: "fixed"}
	deferred := ReviewDisposition{RecordID: "new", FindingID: "M-1", TaskID: "task-a", Status: "deferred", PreviousRecordID: "old"}
	latest := ReviewDisposition{RecordID: "latest", FindingID: "M-2", TaskID: "task-a", Status: "fixed"}
	otherTask := ReviewDisposition{RecordID: "shared", FindingID: "M-1", TaskID: "task-b", Status: "fixed"}
	prior := ReviewDisposition{RecordID: "prior", FindingID: "L-1", TaskID: "task-a", Status: "fixed"}
	v := ReviewBatchView{Runs: []ReviewRunView{
		{Run: ReviewRun{ReviewInput: ReviewInput{RunID: "prior", Role: "PMQA"}, ExecutionStatus: "ok"}, Records: []ReviewDisposition{prior}},
		{Run: ReviewRun{ReviewInput: ReviewInput{RunID: "current", Role: "PMQA"}, ExecutionStatus: "ok"}, Records: []ReviewDisposition{old, latest, deferred, otherTask}},
		{Run: ReviewRun{ReviewInput: ReviewInput{RunID: "failed", Role: "PMQA"}, ExecutionStatus: "failed"}, Records: []ReviewDisposition{old}},
		{Run: ReviewRun{ReviewInput: ReviewInput{RunID: "other", Role: "Security"}, ExecutionStatus: "ok"}, Records: []ReviewDisposition{old}},
	}}
	testassert.DeepEq(t, ReviewRoleFixedRecords(v, "PMQA"), []ReviewDisposition{prior, otherTask, latest}, "latest successful role records")
}

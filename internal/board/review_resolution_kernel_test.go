package board

import (
	"reflect"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/internal/statemachine/reviewdisposition"
	"github.com/dualface/kander/v2/internal/statemachine/reviewplan"
)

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
		if ok != (bits == 7) || !samePlan(before, after) {
			t.Fatalf("add_members(%+v): accepted=%v, plan=%+v", ev, ok, after)
		}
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
	if err := CreateReviewPlan(root, p); err != nil {
		t.Fatal(err)
	}
	deadEndExit(t, root, a, "archived")
	prepareOffPlanRun(t, root, "run-cc", "batch-cc-stray", sha("a"), sha("b"), c)
	before := readOwedPlan(t, root, p.PlanID)
	add := func(ids ...string) error {
		return ExtendReviewPlan(root, ReviewPlanExtension{
			PlanID: p.PlanID, ExpectedRevision: before.Revision, AddMembers: ids,
			Author: "coordinator", Basis: "verify group scan",
		})
	}
	if err := add(b); err == nil || !strings.Contains(err.Error(), "unplanned group member "+c) {
		t.Fatalf("remaining peer did not block addition: %v", err)
	}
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
			if ok != tc.want || after != pair {
				t.Fatalf("%T(%+v) accepted=%v, pair %+v -> %+v", tc.event, tc.event, ok, pair, after)
			}
		}
	}
}

func TestResolutionWhitespaceDoesNotSupplyEvidence(t *testing.T) {
	s := defaultStrayBoard(t, "resolution-fields")
	before := s.revision(t)
	f := s.fixed()
	f.Verification = " \t"
	if err := s.resolve(s.request(t, f)); err == nil {
		t.Fatal("accepted a blank verification")
	}
	f.Status, f.FixCommit, f.Decision = "rejected", "", "user-1"
	if err := s.resolve(s.request(t, f)); err == nil {
		t.Fatal("ignored a present verification on rejection")
	}
	if s.revision(t) != before {
		t.Fatal("failed resolutions changed the plan")
	}
	f.Verification = ""
	s.mustResolveWith(t, f)
}

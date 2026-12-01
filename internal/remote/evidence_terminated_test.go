package remote_test

import (
	"slices"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/remote"
)

func TestEvidenceCleanupTerminatedStandaloneLifecycle(t *testing.T) {
	for _, lifecycle := range []string{"working-archived", "review-trash", "done-archived"} {
		t.Run(lifecycle, func(t *testing.T) {
			var f *integrationFixture
			if lifecycle == "working-archived" {
				f = newIntegrationGitFixture(t)
				f.task = f.claimedTask()
			} else {
				f, _ = movingFixture(t)
				f.moveOnce("", "observation", 2, "second.txt")
				if _, err := f.a.Integrate(t.Context(), f.first, f.options("terminated-attempts")); err != nil {
					t.Fatal(err)
				}
			}
			task, p := f.task.TaskID, f.a.Info.ID
			baseline := api.DeliveryRef(p, task, f.credential.Generation, f.base)
			f.pushRef(f.base, baseline)
			unrelated := f.unrelatedRefs()
			if lifecycle == "done-archived" {
				report := f.completeCleaningWith(func() {
					deliveryGit(t, f.first, "remote", "set-url", "--push", "origin", f.second)
				})
				if report.Err == nil {
					t.Fatal("fixture must leave refs after failed completion cleanup")
				}
				deliveryGit(t, f.first, "remote", "set-url", "--push", "origin", f.bare)
				scope, err := f.a.Project.TaskEvidenceCleanup(t.Context(), task)
				if err != nil || !scope.Ready || !slices.Equal(scope.Tasks, []string{task}) || len(scope.Terminated) != 0 {
					t.Fatalf("done scope %+v %v", scope, err)
				}
			}
			before := f.evidenceRefs()
			state, result := "archived", "cancelled"
			if lifecycle == "review-trash" {
				state, result = "trash", "trashed"
			}
			if lifecycle == "done-archived" {
				result = "completed"
			}
			moved, report, err := f.a.MoveTaskCleaningEvidence(t.Context(), task, api.Move{State: state, Result: result, Reason: "fixture termination", Decision: "fixture decision"})
			if err != nil || moved.State != state || len(report.Deleted) != 0 || report.Err != nil {
				t.Fatalf("move %+v %+v %v", moved, report, err)
			}
			if !slices.Equal(before, f.evidenceRefs()) {
				t.Fatal("termination deleted evidence")
			}
			scope, err := f.a.Project.TaskEvidenceCleanup(t.Context(), task)
			if err != nil || !scope.Ready || len(scope.Tasks) != 0 || !slices.Equal(scope.Terminated, []string{task}) {
				t.Fatalf("terminated scope %+v %v", scope, err)
			}
			if lifecycle != "working-archived" && len(scope.Sources) != 2 {
				t.Fatalf("retired attempts missing %+v", scope)
			}
			for _, source := range scope.Sources {
				if !slices.Contains(before, api.IntegrationSourceRef(p, source.ExecutionID, source.Commit)) {
					t.Fatalf("source missing %+v", source)
				}
			}
			got := f.a.CollectGarbage(t.Context(), remote.GCOptions{Checkout: f.first, Now: time.Now(), OlderThan: 7 * 24 * time.Hour})
			if got.Incomplete() || !slices.Equal(f.evidenceRefs(), sortedRefs(unrelated)) {
				t.Fatalf("gc %+v; refs %v; want %v", got, f.evidenceRefs(), unrelated)
			}
		})
	}
}

func sortedRefs(refs []string) []string {
	out := slices.Clone(refs)
	slices.Sort(out)
	return out
}

// With no wrap-up outstanding, the final move done settles this group. Both
// automatic cleanup entries must leave its terminated member's delivery.
func TestCompletionCleanupLastMoveKeepsTrashMember(t *testing.T) {
	g := newRedeliverGroup(t, "20261201-terminated-last-move-group")
	f := g.f
	if _, err := f.a.Integrate(t.Context(), f.first, g.options); err != nil {
		t.Fatal(err)
	}
	terminated := g.ids[1]
	if _, _, err := f.b.MoveTaskCleaningEvidence(t.Context(), terminated, api.Move{State: "trash", Result: "trashed", Reason: "fixture termination", Decision: "fixture decision"}); err != nil {
		t.Fatal(err)
	}
	g.completeMemberCleaning(t, 0)
	report := g.completeMemberCleaning(t, 2)
	ref := api.DeliveryRef(f.a.Info.ID, terminated, g.owners[1].Generation, f.commit)
	if report.Err != nil || !slices.Contains(f.evidenceRefs(), ref) {
		t.Fatalf("completion %+v", report)
	}
	scope, err := f.a.Project.GroupEvidenceCleanup(t.Context(), g.group)
	if err != nil || !scope.Ready || !slices.Equal(scope.Terminated, []string{terminated}) || len(scope.Tasks) != 2 {
		t.Fatalf("group scope %+v %v", scope, err)
	}
	if report := f.a.CleanGroupEvidence(t.Context(), g.group, f.first); report.Err != nil || !slices.Contains(f.evidenceRefs(), ref) {
		t.Fatalf("group cleanup %+v", report)
	}
	// GC can finish the task evidence once no intent in this client home retains a worktree.
	got := f.a.CollectGarbage(t.Context(), remote.GCOptions{Checkout: f.first, Now: time.Now(), OlderThan: 7 * 24 * time.Hour})
	if got.Incomplete() || slices.Contains(f.evidenceRefs(), ref) {
		t.Fatalf("gc %+v", got)
	}
}

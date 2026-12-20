package server_test

import (
	"encoding/json"
	"reflect"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func sameJSON(t *testing.T, a, b json.RawMessage) bool {
	t.Helper()
	var x, y any
	testassert.NoErr(t, json.Unmarshal(a, &x))
	testassert.NoErr(t, json.Unmarshal(b, &y))

	return reflect.DeepEqual(x, y)
}

func TestSingleMemberPlanPublicationPublishesWithoutCardToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	holder, coordinator := f.project("host-a"), f.project("coordinator")
	task := todoTask(t, holder, "single-plan")
	grant, err := claim(t, holder, task.TaskID, "host-a")
	testassert.NoErr(t, err)

	plan := board.ReviewPlan{Schema: 1, PlanID: "single-plan", Author: "coordinator", Basis: "single member fixture", CWD: "project:" + holder.ID(), ReportLanguage: "en", TaskIDs: []string{task.TaskID}, Batches: []board.ReviewPlanBatch{{BatchID: "single-batch", TaskIDs: []string{task.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: publication fixture", "Security": "N/A: repository policy"}}}}
	payload, err := json.Marshal(plan)
	testassert.NoErr(t, err)

	publication, err := coordinator.PreparePublication(t.Context(), api.PublicationPrepare{ID: "single-plan-material", Operation: "review-plan", Payload: payload, Members: []api.PublicationMember{{TaskID: task.TaskID, Revision: grant.Task.Revision, Generation: grant.Claim.Generation}}})
	testassert.NoErr(t, err)

	proof := &client.Claim{PublicationID: publication.ID}
	_, err = coordinator.ReviewPlan(t.Context(), "single-unconfirmed", plan, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	testassert.NoErr(t, testassert.ErrOf(holder.ConfirmPublication(t.Context(), publication.ID, api.PublicationApproval{TaskID: task.TaskID, Revision: grant.Task.Revision, Generation: grant.Claim.Generation, Digest: publication.Digest}, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})))

	first, err := coordinator.ReviewPlan(t.Context(), "single-publish", plan, proof)
	testassert.NoErr(t, err, "one-member publication was refused")

	published, err := coordinator.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)

	again, err := coordinator.ReviewPlan(t.Context(), "single-retry", plan, proof)
	testassert.False(t, err != nil || !sameJSON(t, first, again), "retry did not return the saved result: first=%s again=%s %v", first, again, err)

	after, err := coordinator.Show(t.Context(), task.TaskID)
	testassert.False(t, err != nil || after.Revision != published.Revision, "retry changed the card revision: %+v %v", after, err)
}

func TestSingleMemberRunPublicationPublishesWithoutCardToken(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	grant, run, direct := prepareRuntime(t, f, p)
	finalization := runtimeFinalization(run)
	testassert.NoErr(t, testassert.ErrOf(p.ReviewRuntime(t.Context(), "single-finalize", run.RunID, "finalize", finalization, &direct)))

	before, err := p.Show(t.Context(), grant.Task.TaskID)
	testassert.NoErr(t, err)

	payload, err := json.Marshal(run.RunID)
	testassert.NoErr(t, err)

	publication, err := p.PreparePublication(t.Context(), api.PublicationPrepare{ID: "single-run-material", Operation: "review-publish:" + run.RunID, Payload: payload, Members: []api.PublicationMember{{TaskID: grant.Task.TaskID, Revision: before.Revision, Generation: grant.Claim.Generation}}})
	testassert.NoErr(t, err)

	proof := &client.Claim{PublicationID: publication.ID, ReviewWriter: direct.ReviewWriter}
	_, err = p.ReviewRuntime(t.Context(), "single-run-unconfirmed", run.RunID, "publish", map[string]string{}, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	testassert.NoErr(t, testassert.ErrOf(p.ConfirmPublication(t.Context(), publication.ID, api.PublicationApproval{TaskID: grant.Task.TaskID, Revision: before.Revision, Generation: grant.Claim.Generation, Digest: publication.Digest}, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})))

	first, err := p.ReviewRuntime(t.Context(), "single-run-publish", run.RunID, "publish", map[string]string{}, proof)
	testassert.NoErr(t, err, "one-member run publication was refused")

	published, err := p.Show(t.Context(), grant.Task.TaskID)
	testassert.NoErr(t, err)

	indexes, err := board.ParseReviewIndexes(published.Text)
	testassert.False(t, err != nil || len(indexes) != 1 || published.Revision != before.Revision+1, "run was not published once: %+v %v", indexes, err)

	again, err := p.ReviewRuntime(t.Context(), "single-run-retry", run.RunID, "publish", map[string]string{}, proof)
	testassert.False(t, err != nil || !sameJSON(t, first, again), "retry did not return the saved result: first=%s again=%s %v", first, again, err)

	after, err := p.Show(t.Context(), grant.Task.TaskID)
	testassert.False(t, err != nil || after.Revision != published.Revision, "retry changed the card revision: %+v %v", after, err)
}

func TestEvidenceCleanupScopeWaitsForCompletion(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	task := todoTask(t, p, "cleanup-scope")
	if value, err := p.TaskEvidenceCleanup(t.Context(), task.TaskID); err != nil || value.Ready || len(value.Tasks) != 0 || len(value.Sources) != 0 {
		t.Fatalf("scope of a todo card: %+v %v", value, err)
	}
	testassert.Err(t, testassert.ErrOf(p.TaskEvidenceCleanup(t.Context(), "20991231-missing-task")), "a missing card answered")
}

func TestEvidenceCleanupTerminatedScope(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	for _, state := range []string{"archived", "trash"} {
		task := todoTask(t, p, "cleanup-"+state)
		result := "cancelled"
		if state == "trash" {
			result = "trashed"
		}
		testassert.NoErr(t, testassert.ErrOf(p.Move(t.Context(), "", task.TaskID, api.Move{State: state, Result: result, Reason: "fixture termination", Decision: "fixture decision"}, nil)))

		scope, err := p.TaskEvidenceCleanup(t.Context(), task.TaskID)
		testassert.False(t, err != nil || !scope.Ready || len(scope.Tasks) != 0 || len(scope.Terminated) != 1 || scope.Terminated[0] != task.TaskID, "%+v %v", scope, err)
	}
}

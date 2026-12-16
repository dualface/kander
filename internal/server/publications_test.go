package server_test

import (
	"encoding/json"
	"reflect"
	"slices"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

type jointReview struct {
	fixture       *fixture
	first, second *client.Project
	plan          board.ReviewPlan
	publication   api.Publication
	grants        map[string]api.ClaimGrant
}

func prepareJointReview(t *testing.T) jointReview {
	t.Helper()
	fixture := newFixture(t)
	a, b := fixture.project("host-a"), fixture.project("host-b")
	first := todoTask(t, a, "joint-one", "20261112-joint-group")
	second := todoTask(t, b, "joint-two", "20261112-joint-group")
	one, err := a.Claim(t.Context(), "", first.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "first-execution", Owner: "codex"})
	testassert.NoErr(t, err)

	two, err := b.Claim(t.Context(), "", second.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "second-execution", Owner: "codex"})
	testassert.NoErr(t, err)

	plan := board.ReviewPlan{Schema: 1, PlanID: "joint-plan", Author: "coordinator", Basis: "joint authority fixture", CWD: "project:" + a.ID(), ReportLanguage: "en", TaskIDs: []string{first.TaskID, second.TaskID}, Batches: []board.ReviewPlanBatch{{BatchID: "joint-batch", TaskIDs: []string{first.TaskID, second.TaskID}, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: publication fixture", "Security": "N/A: repository policy"}}}}
	payload, err := json.Marshal(plan)
	testassert.NoErr(t, err)

	publication, err := a.PreparePublication(t.Context(), api.PublicationPrepare{ID: "joint-material", Operation: "review-plan", Payload: payload, Members: []api.PublicationMember{{TaskID: first.TaskID, Revision: one.Task.Revision, Generation: one.Claim.Generation}, {TaskID: second.TaskID, Revision: two.Task.Revision, Generation: two.Claim.Generation}}})
	testassert.NoErr(t, err)

	return jointReview{fixture: fixture, first: a, second: b, plan: plan, publication: publication, grants: map[string]api.ClaimGrant{first.TaskID: one, second.TaskID: two}}
}

func (j *jointReview) confirm(t *testing.T, index int) {
	t.Helper()
	member := j.publication.Members[index]
	grant := j.grants[member.TaskID]
	project := j.first
	if index == 1 {
		project = j.second
	}
	value, err := project.ConfirmPublication(t.Context(), j.publication.ID, api.PublicationApproval{TaskID: member.TaskID, Revision: member.Revision, Generation: member.Generation, Digest: j.publication.Digest}, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})
	testassert.NoErr(t, err)

	j.publication = value
}

func TestPreparedPublicationReadsWithoutCredentials(t *testing.T) {
	t.Parallel()
	joint := prepareJointReview(t)
	stranger := joint.fixture.project("host-without-credentials")
	read, err := stranger.Publication(t.Context(), joint.publication.ID)
	testassert.NoErr(t, err)
	testassert.False(t, read.Status != "prepared" || read.Operation != "review-plan" || read.Digest != joint.publication.Digest || len(read.Members) != 2 || len(read.Approvals) != 0 || read.CreatedAt.IsZero(), "the read publication is incomplete: %+v", read)

	var stored board.ReviewPlan
	if err := json.Unmarshal(read.Payload, &stored); err != nil || stored.PlanID != joint.plan.PlanID || len(stored.Batches) != 1 {
		t.Fatalf("the read material is not the prepared plan: %v %s", err, read.Payload)
	}
}

func TestJointReviewRecoversPartialConfirmationAndPublishesAtomically(t *testing.T) {
	t.Parallel()
	joint := prepareJointReview(t)
	joint.confirm(t, 0)
	id := joint.first.ID()
	dir, clock := joint.fixture.dir, joint.fixture.clock
	joint.fixture.stop()
	joint.fixture = start(t, dir, clock)
	joint.first, joint.second = joint.fixture.project("host-a"), joint.fixture.project("host-b")
	testassert.Eq(t, joint.first.ID(), id, "restart changed project identity")

	recovered, err := joint.first.Publication(t.Context(), joint.publication.ID)
	testassert.False(t, err != nil || len(recovered.Approvals) != 1 || recovered.Digest != joint.publication.Digest, "partial confirmation was not recovered: %+v %v", recovered, err)

	joint.publication = recovered
	joint.confirm(t, 1)

	observer := joint.fixture.project("coordinator")
	testassert.NoErr(t, testassert.ErrOf(observer.ReviewPlan(t.Context(), "joint-commit", joint.plan, &client.Claim{PublicationID: joint.publication.ID})))

	first, err := observer.Show(t.Context(), joint.plan.TaskIDs[0])
	testassert.NoErr(t, err)

	second, err := observer.Show(t.Context(), joint.plan.TaskIDs[1])
	testassert.NoErr(t, err)
	testassert.False(t, first.OperationID == "" || first.OperationID != second.OperationID, "members were not published in one redo transaction")

	committed, err := observer.Publication(t.Context(), joint.publication.ID)
	testassert.False(t, err != nil || committed.Status != "published" || len(committed.Result) == 0, "joint publication lost its receipt: %+v %v", committed, err)
	testassert.NoErr(t, testassert.ErrOf(observer.ReviewPlan(t.Context(), "joint-retry", joint.plan, &client.Claim{PublicationID: joint.publication.ID})))

	again, err := observer.Show(t.Context(), first.TaskID)
	testassert.False(t, err != nil || again.Revision != first.Revision, "publication retry changed the card version")
}

func TestJointReviewPublishesWithLapsedMembers(t *testing.T) {
	t.Parallel()
	joint := prepareJointReview(t)
	joint.confirm(t, 0)
	joint.confirm(t, 1)
	joint.fixture.clock.advance(91 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(joint.first.ReviewPlan(t.Context(), "lapsed-joint", joint.plan, &client.Claim{PublicationID: joint.publication.ID})), "lapsed members refused the joint operation")

	publication, err := joint.first.Publication(t.Context(), joint.publication.ID)
	testassert.False(t, err != nil || publication.Status == "prepared", "joint operation of lapsed members was not published: %+v %v", publication, err)
}

func TestJointReviewRejectsChangedVersionsAndExecutions(t *testing.T) {
	t.Parallel()
	for _, change := range []string{"revision", "takeover"} {
		t.Run(change, func(t *testing.T) {
			joint := prepareJointReview(t)
			joint.confirm(t, 0)
			joint.confirm(t, 1)
			firstID, secondID := joint.plan.TaskIDs[0], joint.plan.TaskIDs[1]
			first, second := joint.grants[firstID], joint.grants[secondID]
			expected := api.CodeLeaseInvalid
			switch change {
			case "revision":
				own := client.Claim{Token: first.Token, Generation: first.Claim.Generation}
				testassert.NoErr(t, testassert.ErrOf(joint.first.PutDocument(t.Context(), "", firstID, api.Document{Path: "report.md", Text: "new execution evidence", ExpectedRevision: first.Task.Revision}, &own)))

				expected = api.CodeRevisionConflict
			case "takeover":
				joint.fixture.clock.advance(45 * time.Second)
				testassert.NoErr(t, testassert.ErrOf(joint.first.Renew(t.Context(), firstID, client.Claim{Token: first.Token, Generation: first.Claim.Generation})))

				joint.fixture.clock.advance(46 * time.Second)
				successor := joint.fixture.project("host-c")
				testassert.NoErr(t, testassert.ErrOf(successor.Takeover(t.Context(), "", secondID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-c", ExecutionID: "successor", Owner: "codex", ExpectedGeneration: second.Claim.Generation, Decision: "explicit test takeover"})))
			}
			_, err := joint.first.ReviewPlan(t.Context(), "stale-joint", joint.plan, &client.Claim{PublicationID: joint.publication.ID})
			expectCode(t, err, expected)
			publication, err := joint.first.Publication(t.Context(), joint.publication.ID)
			testassert.False(t, err != nil || publication.Status != "prepared", "stale joint operation published evidence")

			unchanged, err := joint.first.Show(t.Context(), secondID)
			testassert.False(t, err != nil || unchanged.Revision != second.Task.Revision, "rejected joint operation changed another member: %+v %v", unchanged, err)
		})
	}
}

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
	task := todoTask(t, holder, "single-plan", "20261118-single-group")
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
	member := todoTask(t, p, "cleanup-member", "20261125-cleanup-scope-group")
	if value, err := p.TaskEvidenceCleanup(t.Context(), member.TaskID); err != nil || value.Ready {
		t.Fatalf("scope of an unfinished group member: %+v %v", value, err)
	}
	if value, err := p.GroupEvidenceCleanup(t.Context(), "20261125-cleanup-scope-group"); err != nil || value.Ready {
		t.Fatalf("scope of an unfinished group: %+v %v", value, err)
	}
	expectCode(t, testassert.ErrOf(p.GroupEvidenceCleanup(t.Context(), "Not-A-Group")), api.CodeInvalidRequest)
	testassert.Err(t, testassert.ErrOf(p.TaskEvidenceCleanup(t.Context(), "20991231-missing-task")), "a missing card answered")
}

func TestEvidenceCleanupTerminatedScope(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	group := "20261201-terminated-cleanup-group"
	var terminated []string
	for _, state := range []string{"archived", "trash"} {
		for _, membership := range []string{"", group} {
			task := todoTask(t, p, "cleanup-"+state+map[bool]string{true: "-member"}[membership != ""], membership)
			result := "cancelled"
			if state == "trash" {
				result = "trashed"
			}
			testassert.NoErr(t, testassert.ErrOf(p.Move(t.Context(), "", task.TaskID, api.Move{State: state, Result: result, Reason: "fixture termination", Decision: "fixture decision"}, nil)))

			if membership == "" {
				scope, err := p.TaskEvidenceCleanup(t.Context(), task.TaskID)
				testassert.False(t, err != nil || !scope.Ready || len(scope.Tasks) != 0 || len(scope.Terminated) != 1 || scope.Terminated[0] != task.TaskID, "%+v %v", scope, err)
			} else {
				terminated = append(terminated, task.TaskID)
			}
		}
	}
	slices.Sort(terminated)
	scope, err := p.GroupEvidenceCleanup(t.Context(), group)
	testassert.False(t, err != nil || !scope.Ready || len(scope.Tasks) != 0 || !slices.Equal(scope.Terminated, terminated), "%+v %v", scope, err)

	todoTask(t, p, "cleanup-active-member", group)
	if scope, err := p.GroupEvidenceCleanup(t.Context(), group); err != nil || scope.Ready {
		t.Fatalf("unsettled group %+v %v", scope, err)
	}
}

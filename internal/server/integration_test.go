package server_test

import (
	"encoding/json"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func integrationTask(t *testing.T, f *fixture, p *client.Project, host, slug string) (api.IntegrationMember, api.ClaimGrant) {
	t.Helper()
	commit := strings.Repeat("b", 40)
	return integrationTaskAt(t, f, p, host, slug, commit, commit)
}

func integrationTaskAt(t *testing.T, f *fixture, p *client.Project, host, slug, delivery, target string) (api.IntegrationMember, api.ClaimGrant) {
	t.Helper()
	return integrationTaskPlan(t, f, p, host, slug, delivery, target, true)
}

func integrationTaskPlan(t *testing.T, f *fixture, p *client.Project, host, slug, delivery, target string, sealed bool, launch ...api.StartInput) (api.IntegrationMember, api.ClaimGrant) {
	t.Helper()
	task := todoTask(t, p, slug)
	text := strings.Replace(task.Text, "- TASK_BRANCH:", "- TASK_BRANCH: task/"+slug, 1)
	task, err := p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)

	input := api.ClaimRequest{BranchMode: "main-develop", ClientID: host, ExecutionID: "exec-" + host, Owner: "claude"}
	if len(launch) != 0 {
		input.Start = &launch[0]
	}
	grant, err := p.Claim(t.Context(), "", task.TaskID, input)
	testassert.NoErr(t, err)

	own := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	recordNoResiduals(t, p, task.TaskID, own)
	if input.Start != nil {
		grant.Task, err = p.Execution(t.Context(), "", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, own)
		testassert.NoErr(t, err)
	}
	base, commit := strings.Repeat("a", 40), delivery
	testassert.NoErr(t, testassert.ErrOf(p.PublishDelivery(t.Context(), "", api.DeliveryEvidence{Purpose: "delivery", TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, CardRevision: grant.Task.Revision, Commit: commit, Ref: api.DeliveryRef(p.ID(), task.TaskID, grant.Claim.Generation, commit), Remote: "git@example.invalid:demo.git", ObservedAt: f.clock.now()}, own)))

	task, err = p.Move(t.Context(), "", task.TaskID, api.Move{State: "review", DeliveryCommit: commit}, &own)
	testassert.NoErr(t, err)

	plan := board.ReviewPlan{Schema: 1, PlanID: "integration-plan-" + slug, Sealed: sealed, Author: "coordinator", Basis: "integration fixture", CWD: "project:" + p.ID(), ReportLanguage: "en", TaskIDs: []string{task.TaskID}, Batches: []board.ReviewPlanBatch{{BatchID: "integration-batch-" + slug, TaskIDs: []string{task.TaskID}, Base: base, TargetCommit: target, Requirements: map[string]string{"PMQA": "N/A: lease fixture", "Security": "N/A: repository policy"}}}}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(t.Context(), "", plan, &own)))

	raw, err := p.ReviewBatchView(t.Context(), plan.Batches[0].BatchID)
	testassert.NoErr(t, err)

	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(raw, &view))

	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)

	body := map[string]any{"request": request, "evidence": board.ReviewGitEvidence{CWD: plan.CWD, Head: target, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewClose(t.Context(), "", body, &own)))

	current, err := p.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)

	return api.IntegrationMember{TaskID: task.TaskID, Revision: current.Revision, Generation: grant.Claim.Generation, DeliveryCommit: commit}, grant
}
func integrationInput(t *testing.T, p *client.Project, member api.IntegrationMember, actor, execution string) api.IntegrationRequest {
	t.Helper()
	target := "refs/heads/v2"
	observation, err := p.IntegrationObservation(t.Context(), api.IntegrationID(target))
	testassert.NoErr(t, err)

	base, commit := strings.Repeat("a", 40), member.DeliveryCommit
	input := api.IntegrationRequest{Purpose: "deliver", TargetRef: target, BaseCommit: base, ExpectedTarget: base, Commit: commit, ExecutionID: execution, ActorExecutionID: actor, Decision: "explicitly integrate the reviewed fixture into v2", Members: []api.IntegrationMember{member}, ObservationTicket: observation.Ticket, Edges: []api.IntegrationEdge{{Ancestor: base, Descendant: commit}, {Ancestor: commit, Descendant: commit}}}
	if observation.Integration != nil {
		input.ExpectedRevision, input.ExpectedGeneration = observation.Integration.Revision, observation.Integration.Generation
	}
	return input
}

func TestIntegrationLeaseHasOneWinnerAndFencesLateGeneration(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	one, first := integrationTask(t, f, a, "host-a", "integrate-one")
	two, second := integrationTask(t, f, b, "host-b", "integrate-two")
	requests := []api.IntegrationRequest{integrationInput(t, a, one, first.Claim.ExecutionID, "integration-one"), integrationInput(t, b, two, second.Claim.ExecutionID, "integration-two")}
	projects := []*client.Project{a, b}
	owners := []client.Claim{{Token: first.Token, Generation: first.Claim.Generation}, {Token: second.Token, Generation: second.Claim.Generation}}
	grants := make([]api.IntegrationGrant, 2)
	failures := make([]error, 2)
	var racers sync.WaitGroup
	for i := range 2 {
		racers.Go(func() { grants[i], failures[i] = projects[i].ClaimIntegration(t.Context(), "", requests[i], owners[i]) })
	}
	racers.Wait()
	winner := -1
	for i, err := range failures {
		if err == nil {
			testassert.Eq(t, winner, -1, "two target leases were granted")

			winner = i
		} else {
			expectCode(t, err, api.CodeLeaseActive)
		}
	}
	testassert.False(t, winner < 0, "no target lease: %v", failures)

	granted := grants[winner]
	target := granted.Integration.ID
	old := client.Claim{Token: granted.Token, Generation: granted.Integration.Generation}
	public, err := a.Integration(t.Context(), target)
	raw, _ := json.Marshal(public)
	testassert.False(t, err != nil || strings.Contains(string(raw), granted.Token), "public lease leaked token: %v", err)

	expectCode(t, testassert.ErrOf(projects[1-winner].RenewIntegration(t.Context(), target, old)), api.CodeHeldByOther)

	f.clock.advance(45 * time.Second)
	for i, member := range []api.IntegrationMember{one, two} {
		testassert.NoErr(t, testassert.ErrOf(projects[i].Renew(t.Context(), member.TaskID, owners[i])))
	}
	f.clock.advance(46 * time.Second)
	lapsed, err := a.Integration(t.Context(), target)
	testassert.False(t, err != nil || lapsed.Status != api.ClaimLapsed, "expired target: %+v %v", lapsed, err)

	nextIndex := 1 - winner
	next := integrationInput(t, projects[nextIndex], []api.IntegrationMember{one, two}[nextIndex], []api.ClaimGrant{first, second}[nextIndex].Claim.ExecutionID, "integration-successor")
	successor, err := projects[nextIndex].ClaimIntegration(t.Context(), "explicit-target-handoff", next, owners[nextIndex])
	testassert.False(t, err != nil || successor.Integration.Generation != 2, "target handoff: %+v %v", successor, err)

	expectCode(t, testassert.ErrOf(projects[winner].RenewIntegration(t.Context(), target, old)), api.CodeTakenOver)
	expectCode(t, testassert.ErrOf(projects[winner].IntegrationAction(t.Context(), "late-old-push", target, api.IntegrationCommand{Action: "pushing", ExpectedRevision: granted.Integration.Revision}, old)), api.CodeTakenOver)

	for _, member := range []api.IntegrationMember{one, two} {
		current, err := a.Show(t.Context(), member.TaskID)
		testassert.False(t, err != nil || current.Revision != member.Revision, "target ownership changed card content")
	}
	replay, err := projects[nextIndex].ClaimIntegration(t.Context(), "explicit-target-handoff", next, owners[nextIndex])
	testassert.False(t, err != nil || replay.Token != successor.Token || replay.Integration.Revision != successor.Integration.Revision, "target receipt replay: %+v %v", replay, err)
}

func TestIntegrationIntentAndConfirmationSurviveRestartWithoutCardWrites(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	member, taskGrant := integrationTask(t, f, p, "host-a", "integrate-restart")
	input := integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "target-executor")
	grant, err := p.ClaimIntegration(t.Context(), "target-claim", input, client.Claim{Token: taskGrant.Token, Generation: taskGrant.Claim.Generation})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
	observation, err := p.IntegrationObservation(t.Context(), grant.Integration.ID)
	testassert.NoErr(t, err)

	pushing, err := p.IntegrationAction(t.Context(), "reserve-push", grant.Integration.ID, api.IntegrationCommand{Action: "pushing", ExpectedRevision: grant.Integration.Revision, ObservedTarget: input.ExpectedTarget, ObservationTicket: observation.Ticket}, proof)
	testassert.False(t, err != nil || pushing.Phase != "pushing", "push intent: %+v %v", pushing, err)

	dir, clock := f.dir, f.clock
	f.stop()
	f = start(t, dir, clock)
	p = f.project("host-a")
	recovered, err := p.Integration(t.Context(), grant.Integration.ID)
	testassert.False(t, err != nil || recovered.Phase != "pushing" || recovered.Revision != pushing.Revision, "lost uncertain intent: %+v %v", recovered, err)

	observation, err = p.IntegrationObservation(t.Context(), grant.Integration.ID)
	testassert.NoErr(t, err)

	confirmation := api.IntegrationCommand{Action: "confirm", ExpectedRevision: pushing.Revision, ObservedTarget: input.Commit, ObservedAt: time.Now().UTC(), ObservationTicket: observation.Ticket, Edges: []api.IntegrationEdge{{Ancestor: input.Commit, Descendant: input.Commit}}}
	complete, err := p.IntegrationAction(t.Context(), "confirm-pushed-sha", grant.Integration.ID, confirmation, proof)
	testassert.False(t, err != nil || complete.Phase != "integrated" || complete.Status != api.ClaimReleased, "confirmation: %+v %v", complete, err)

	again, err := p.IntegrationAction(t.Context(), "confirm-pushed-sha", grant.Integration.ID, confirmation, proof)
	testassert.False(t, err != nil || again.Revision != complete.Revision, "confirmation receipt: %+v %v", again, err)

	current, err := p.Show(t.Context(), member.TaskID)
	testassert.False(t, err != nil || current.Revision != member.Revision, "target facts changed card revision")

	expectCode(t, testassert.ErrOf(p.RenewIntegration(t.Context(), grant.Integration.ID, proof)), api.CodeLeaseInvalid)
}

func TestIntegrationRejectsStaleFactsAndAllowsAuditedReleaseAfterProgress(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	member, taskGrant := integrationTask(t, f, p, "host-a", "integrate-facts")
	owner := client.Claim{Token: taskGrant.Token, Generation: taskGrant.Claim.Generation}
	input := integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "stale-observation")
	f.clock.advance(31 * time.Second)
	expectCode(t, testassert.ErrOf(p.ClaimIntegration(t.Context(), "stale-target-observation", input, owner)), api.CodeEvidenceIncomplete)

	input = integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "missing-edges")
	input.Edges = nil
	expectCode(t, testassert.ErrOf(p.ClaimIntegration(t.Context(), "missing-target-edges", input, owner)), api.CodeEvidenceIncomplete)

	input = integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "current-material")
	grant, err := p.ClaimIntegration(t.Context(), "current-target", input, owner)
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
	updated, err := p.PutDocument(t.Context(), "later-member-progress", member.TaskID, api.Document{Path: "progress.md", Text: "progress after target reservation", ExpectedRevision: member.Revision}, &owner)
	testassert.NoErr(t, err)

	observation, err := p.IntegrationObservation(t.Context(), grant.Integration.ID)
	testassert.NoErr(t, err)

	command := api.IntegrationCommand{Action: "pushing", ExpectedRevision: grant.Integration.Revision, ObservedTarget: input.ExpectedTarget, ObservationTicket: observation.Ticket}
	expectCode(t, testassert.ErrOf(p.IntegrationAction(t.Context(), "stale-push-intent", grant.Integration.ID, command, proof)), api.CodeRevisionConflict)

	command.Action, command.Decision = "release", "explicitly abandon stale material after inspecting the unchanged remote"
	released, err := p.IntegrationAction(t.Context(), "release-stale-reservation", grant.Integration.ID, command, proof)
	testassert.False(t, err != nil || released.Status != api.ClaimReleased || released.Phase != "released", "stale reservation could not release: %+v %v", released, err)

	current, err := p.Show(t.Context(), member.TaskID)
	testassert.False(t, err != nil || current.Revision != updated.Revision, "target cleanup changed member progress")
}

func TestIntegrationRequiresCompleteGroupAndPrivateCoordinatorAuthority(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	request := groupRequest(t, p)
	coordinator, err := p.ClaimGroup(t.Context(), "integration-coordinator", request.Request.GroupID, request, nil)
	testassert.NoErr(t, err)

	base := strings.Repeat("a", 40)
	target := "refs/heads/group/" + request.Request.GroupID
	observation, err := p.IntegrationObservation(t.Context(), api.IntegrationID(target))
	testassert.NoErr(t, err)

	input := api.IntegrationRequest{Purpose: "initialize", TargetRef: target, BaseCommit: base, Commit: base, GroupID: request.Request.GroupID, ExecutionID: "group-initialization", ActorExecutionID: request.ExecutionID, Decision: "initialize the confirmed group anchor", ObservationTicket: observation.Ticket, Edges: []api.IntegrationEdge{{Ancestor: base, Descendant: base}}}
	for _, id := range request.Request.Members {
		task, err := p.Show(t.Context(), id)
		testassert.NoErr(t, err)

		input.Members = append(input.Members, api.IntegrationMember{TaskID: id, Revision: task.Revision})
	}
	proof := client.Claim{Token: coordinator.Token, Generation: coordinator.Claim.Generation}
	incomplete := input
	incomplete.Members = input.Members[:1]
	testassert.Err(t, testassert.ErrOf(p.ClaimIntegration(t.Context(), "incomplete-group", incomplete, proof)), "omitted group member was accepted")

	publicLabel := client.Claim{Token: coordinator.Checkpoint.Authority.Token, Generation: coordinator.Claim.Generation}
	expectCode(t, testassert.ErrOf(p.ClaimIntegration(t.Context(), "public-coordinator-label", input, publicLabel)), api.CodeHeldByOther)

	grant, err := p.ClaimIntegration(t.Context(), "complete-group-anchor", input, proof)
	testassert.False(t, err != nil || grant.Integration.Request.GroupID != request.Request.GroupID, "group initialization claim: %+v %v", grant, err)

	for _, member := range input.Members {
		task, err := p.Show(t.Context(), member.TaskID)
		testassert.False(t, err != nil || task.State != "todo" || task.Revision != member.Revision, "group target claim wrote a member")
	}
}

func TestIntegrationCanConfirmAlreadyContainedSourceAndRetainHistoricalResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	member, taskGrant := integrationTask(t, f, p, "host-a", "integrate-contained")
	input := integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "contained-source")
	input.ExpectedTarget, input.BaseCommit = strings.Repeat("c", 40), strings.Repeat("c", 40)
	input.AlreadyContained = true
	input.Edges = []api.IntegrationEdge{{Ancestor: input.Commit, Descendant: input.ExpectedTarget}, {Ancestor: member.DeliveryCommit, Descendant: input.Commit}}
	grant, err := p.ClaimIntegration(t.Context(), "contained-target-claim", input, client.Claim{Token: taskGrant.Token, Generation: taskGrant.Claim.Generation})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
	observation, err := p.IntegrationObservation(t.Context(), grant.Integration.ID)
	testassert.NoErr(t, err)

	expectCode(t, testassert.ErrOf(p.IntegrationAction(t.Context(), "contained-cannot-push", grant.Integration.ID, api.IntegrationCommand{Action: "pushing", ExpectedRevision: grant.Integration.Revision, ObservedTarget: input.ExpectedTarget, ObservationTicket: observation.Ticket}, proof)), api.CodeEvidenceIncomplete)

	confirmed, err := p.IntegrationAction(t.Context(), "confirm-contained-source", grant.Integration.ID, api.IntegrationCommand{Action: "confirm", ExpectedRevision: grant.Integration.Revision, ObservedTarget: input.ExpectedTarget, ObservedAt: time.Now().UTC(), ObservationTicket: observation.Ticket, Edges: []api.IntegrationEdge{{Ancestor: input.Commit, Descendant: input.ExpectedTarget}}}, proof)
	testassert.False(t, err != nil || confirmed.Phase != "integrated", "contained confirmation: %+v %v", confirmed, err)

	next := integrationInput(t, p, member, taskGrant.Claim.ExecutionID, "later-contained-operation")
	next.ExpectedTarget, next.BaseCommit, next.AlreadyContained = input.ExpectedTarget, input.BaseCommit, true
	next.Edges = input.Edges
	testassert.NoErr(t, testassert.ErrOf(p.ClaimIntegration(t.Context(), "later-target-operation", next, client.Claim{Token: taskGrant.Token, Generation: taskGrant.Claim.Generation})))

	old, err := p.IntegrationExecution(t.Context(), grant.Integration.ID, input.ExecutionID)
	testassert.False(t, err != nil || old.Phase != "integrated" || old.Generation != confirmed.Generation || old.ObservedTarget != input.ExpectedTarget, "lost completed integration history: %+v %v", old, err)
}

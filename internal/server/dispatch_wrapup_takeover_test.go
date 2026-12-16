package server_test

import (
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

type retainedWrapUp struct {
	f           *fixture
	a, b        *client.Project
	task        string
	member      api.IntegrationMember
	integration api.Integration
	oldProof    client.Claim
	newGrant    api.ClaimGrant
	newProof    client.Claim
	round       board.Dispatch
}

func TestTaskIndexAfterDispatchWrapUpGrant(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	commit := strings.Repeat("b", 40)
	member, grant := integrationTaskPlan(t, f, p, "host-a", "indexed-wrap-up", commit, commit, true,
		api.StartInput{Session: "claude index-wrap-up", Window: "tmux:$1:@1:%1"})
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	integration := integrate(t, p, integrationInput(t, p, member, grant.Claim.ExecutionID, "indexed-integration"), "index-wrap", proof)
	input := wrapUpRound(t, p, member, integration, "indexed-wrap")
	round, err := p.DispatchAction(t.Context(), "", member.TaskID, "prepare", api.DispatchCommand{Input: &input, CardRevision: member.Revision}, proof)
	if err != nil {
		t.Fatal(err)
	}
	card, err := p.Show(t.Context(), member.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	exit := board.WrapUpExitEvidence{Outcome: "stopped", CardRevision: card.Revision, ObservedAt: f.clock.now(),
		Session: board.MetadataFrom(card.Text, board.FieldSession), Window: board.MetadataFrom(card.Text, board.FieldWindow),
		Owner: board.MetadataFrom(card.Text, board.FieldOwner), StartedAt: board.MetadataFrom(card.Text, board.FieldStartedAt)}
	restricted, err := p.DispatchAction(t.Context(), "", member.TaskID, "authorize-wrap-up", api.DispatchCommand{
		DispatchID: input.ID, Revision: round.Revision, Exit: &exit, Author: "coordinator", Reason: "executor stopped",
	}, proof)
	if err != nil || restricted.WrapUpAuthority == nil || restricted.Authorization.Epoch != round.Authorization.Epoch+1 {
		t.Fatalf("restricted grant: %+v %v", restricted, err)
	}
}

func wrapUpRound(t *testing.T, p *client.Project, member api.IntegrationMember, integration api.Integration, id string) board.DispatchInput {
	t.Helper()
	git := board.DispatchIntegration{
		IntegrationID: integration.ID, IntegrationExecution: integration.Request.ExecutionID, IntegrationGeneration: integration.Generation,
		DispatchID: id, TaskID: member.TaskID, CWD: "project:" + p.ID(),
		SourceCommit: integration.Request.Commit, ReviewTarget: integration.Request.Commit, ReviewBase: strings.Repeat("a", 40),
		TargetCommit: integration.ObservedTarget, TargetRef: integration.Request.TargetRef,
		Author: "coordinator", Basis: "wrap-up fixture", VerifiedAt: time.Now().UTC().Add(-time.Second),
	}
	binding := board.DispatchWrapUpBinding{Artifact: board.ArtifactReference{TaskID: member.TaskID, Path: "dispatches/" + id + "/integration.json"}, Git: git}
	return board.DispatchInput{ID: id, TaskID: member.TaskID, Kind: "wrap-up", Message: "Record completion and clean the execution workspace", Base: integration.Request.Commit, Evidence: board.DispatchEvidence{WrapUp: &binding}}
}

func integrate(t *testing.T, p *client.Project, input api.IntegrationRequest, key string, owner client.Claim) api.Integration {
	t.Helper()
	grant, err := p.ClaimIntegration(t.Context(), key+"-claim", input, owner)
	if err != nil {
		t.Fatal(err)
	}
	proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
	observation, err := p.IntegrationObservation(t.Context(), grant.Integration.ID)
	if err != nil {
		t.Fatal(err)
	}
	pushing, err := p.IntegrationAction(t.Context(), key+"-pushing", grant.Integration.ID, api.IntegrationCommand{Action: "pushing", ExpectedRevision: grant.Integration.Revision, ObservedTarget: input.ExpectedTarget, ObservationTicket: observation.Ticket}, proof)
	if err != nil {
		t.Fatal(err)
	}
	if observation, err = p.IntegrationObservation(t.Context(), grant.Integration.ID); err != nil {
		t.Fatal(err)
	}
	done, err := p.IntegrationAction(t.Context(), key+"-confirm", grant.Integration.ID, api.IntegrationCommand{Action: "confirm", ExpectedRevision: pushing.Revision, ObservedTarget: input.Commit, ObservedAt: time.Now().UTC(), ObservationTicket: observation.Ticket, Edges: []api.IntegrationEdge{{Ancestor: input.Commit, Descendant: input.Commit}}}, proof)
	if err != nil || done.Phase != "integrated" {
		t.Fatalf("integration: %+v %v", done, err)
	}
	return done
}

func retainWrapUp(t *testing.T, slug string) *retainedWrapUp {
	t.Helper()
	f := newFixture(t)
	r := &retainedWrapUp{f: f}
	r.a, r.b = f.project("host-a"), f.project("host-b")
	member, first := integrationTask(t, f, r.a, "host-a", slug)
	r.member, r.task = member, member.TaskID
	r.oldProof = client.Claim{Token: first.Token, Generation: first.Claim.Generation}
	r.integration = integrate(t, r.a, integrationInput(t, r.a, member, first.Claim.ExecutionID, "wrap-up-integration"), "g1", r.oldProof)
	current, err := r.a.Show(t.Context(), r.task)
	if err != nil {
		t.Fatal(err)
	}
	input := wrapUpRound(t, r.a, member, r.integration, slug+"-wrap-up")
	prepared, err := r.a.DispatchAction(t.Context(), "prepare-"+slug, r.task, "prepare", api.DispatchCommand{Input: &input, CardRevision: current.Revision}, r.oldProof)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := r.a.Move(t.Context(), "accept-"+slug, r.task, api.Move{State: "working", Authorization: prepared.Authorization}, &r.oldProof); err != nil {
		t.Fatal(err)
	}
	if r.round, err = r.a.Dispatch(t.Context(), r.task, input.ID); err != nil || r.round.State != board.DispatchAccepted {
		t.Fatalf("accepted round: %+v %v", r.round, err)
	}
	f.clock.advance(91 * time.Second)
	r.newGrant, err = r.b.Takeover(t.Context(), "", r.task, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "wrap-up-successor", Owner: "codex", Decision: "explicit takeover fixture", ExpectedGeneration: first.Claim.Generation, Dispatch: &board.DispatchTakeover{Authorization: r.round.Authorization, Revision: r.round.Revision, Mode: "retain"}})
	if err != nil {
		t.Fatal(err)
	}
	r.newProof = client.Claim{Token: r.newGrant.Token, Generation: r.newGrant.Claim.Generation}
	return r
}

func (r *retainedWrapUp) end(t *testing.T, key string, proof client.Claim, state board.DispatchState) error {
	t.Helper()
	_, err := r.b.DispatchAction(t.Context(), key, r.task, "end", api.DispatchCommand{DispatchID: r.round.Input.ID, Revision: r.round.Revision, State: state, Reason: "the executing agent was replaced", Decision: "user decision fixture"}, proof)
	return err
}

func TestSuccessorGenerationEndsRetainedWrapUpRound(t *testing.T) {
	for _, state := range []board.DispatchState{board.DispatchCancelled, board.DispatchFailed} {
		t.Run(string(state), func(t *testing.T) {
			r := retainWrapUp(t, "retained-"+string(state))
			ctx := t.Context()
			err := r.end(t, "old-generation-end", r.oldProof, state)
			if !api.IsCode(err, api.CodeTakenOver) {
				t.Fatalf("old generation ended the round: %v", err)
			}
			if kept, err := r.b.Dispatch(ctx, r.task, r.round.Input.ID); err != nil || kept.State != board.DispatchAccepted || kept.Revision != r.round.Revision {
				t.Fatalf("rejected end changed the round: %+v %v", kept, err)
			}
			if err := r.end(t, "successor-end", r.newProof, state); err != nil {
				t.Fatalf("successor could not end the retained round: %v", err)
			}
			ended, err := r.b.Dispatch(ctx, r.task, r.round.Input.ID)
			if err != nil || ended.State != state {
				t.Fatalf("round after end: %+v %v", ended, err)
			}
			card, err := r.b.Show(ctx, r.task)
			if err != nil || board.MetadataFrom(card.Text, "DISPATCH_ID") != "" || board.MetadataFrom(card.Text, "EXECUTION_EPOCH") != "" {
				t.Fatalf("binding survived the end: %v\n%s", err, card.Text)
			}
			if _, err := r.b.Execution(ctx, "", r.task, api.ExecutionUpdate{Action: api.ExecutionConfirm}, r.newProof); err != nil {
				t.Fatal(err)
			}
			card, err = r.b.Show(ctx, r.task)
			if err != nil {
				t.Fatal(err)
			}
			next := wrapUpRound(t, r.b, r.member, r.integration, r.round.Input.ID+"-again")
			_, err = r.b.DispatchAction(ctx, "prepare-old-integration", r.task, "prepare", api.DispatchCommand{Input: &next, CardRevision: card.Revision}, r.newProof)
			expectCode(t, err, api.CodeLeaseInvalid)
		})
	}
}

func TestSuccessorGenerationFinishesWrapUpAfterEndingRetainedRound(t *testing.T) {
	r := retainWrapUp(t, "recovered-wrap-up")
	ctx := t.Context()
	if err := r.end(t, "successor-end", r.newProof, board.DispatchCancelled); err != nil {
		t.Fatalf("successor could not end the retained round: %v", err)
	}
	if _, err := r.b.Execution(ctx, "", r.task, api.ExecutionUpdate{Action: api.ExecutionConfirm}, r.newProof); err != nil {
		t.Fatal(err)
	}
	commit := r.member.DeliveryCommit
	stageDelivery(t, r.b, r.newGrant, commit)
	reviewed, err := r.b.Move(ctx, "successor-review", r.task, api.Move{State: "review", DeliveryCommit: commit}, &r.newProof)
	if err != nil {
		t.Fatalf("successor could not return the card to review: %v", err)
	}
	member := api.IntegrationMember{TaskID: r.task, Revision: reviewed.Revision, Generation: r.newGrant.Claim.Generation, DeliveryCommit: commit}

	request := integrationInput(t, r.b, member, r.newGrant.Claim.ExecutionID, "successor-integration")
	request.ExpectedTarget, request.BaseCommit, request.AlreadyContained = commit, commit, true
	request.Edges = []api.IntegrationEdge{{Ancestor: commit, Descendant: commit}}
	grant, err := r.b.ClaimIntegration(ctx, "successor-integration-claim", request, r.newProof)
	if err != nil {
		t.Fatalf("successor could not claim the final integration: %v", err)
	}
	observation, err := r.b.IntegrationObservation(ctx, grant.Integration.ID)
	if err != nil {
		t.Fatal(err)
	}
	integration, err := r.b.IntegrationAction(ctx, "successor-integration-confirm", grant.Integration.ID, api.IntegrationCommand{Action: "confirm", ExpectedRevision: grant.Integration.Revision, ObservedTarget: commit, ObservedAt: time.Now().UTC(), ObservationTicket: observation.Ticket, Edges: request.Edges}, client.Claim{Token: grant.Token, Generation: grant.Integration.Generation})
	if err != nil || integration.Phase != "integrated" {
		t.Fatalf("successor integration: %+v %v", integration, err)
	}
	input := wrapUpRound(t, r.b, member, integration, r.round.Input.ID+"-again")
	prepared, err := r.b.DispatchAction(ctx, "prepare-successor-wrap-up", r.task, "prepare", api.DispatchCommand{Input: &input, CardRevision: reviewed.Revision}, r.newProof)
	if err != nil {
		t.Fatalf("successor could not prepare a wrap-up on its own integration: %v", err)
	}
	if _, err := r.b.Move(ctx, "accept-successor-wrap-up", r.task, api.Move{State: "working", Authorization: prepared.Authorization}, &r.newProof); err != nil {
		t.Fatal(err)
	}
	done, err := r.b.Move(ctx, "complete-successor-wrap-up", r.task, api.Move{State: "done", Result: "completed", Authorization: prepared.Authorization, DeliveryCommit: commit}, &r.newProof)
	if err != nil || done.State != "done" {
		t.Fatalf("successor completion: %+v %v", done, err)
	}
}

func TestWrapUpCompletionRefusalNamesSourceCommit(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	member, grant := integrationTask(t, f, p, "host-a", "wrap-up-refusal")
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	integration := integrate(t, p, integrationInput(t, p, member, grant.Claim.ExecutionID, "wrap-up-refusal-integration"), "refusal", proof)
	current, err := p.Show(ctx, member.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	input := wrapUpRound(t, p, member, integration, "wrap-up-refusal-round")
	prepared, err := p.DispatchAction(ctx, "prepare-refusal", member.TaskID, "prepare", api.DispatchCommand{Input: &input, CardRevision: current.Revision}, proof)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Move(ctx, "accept-refusal", member.TaskID, api.Move{State: "working", Authorization: prepared.Authorization}, &proof); err != nil {
		t.Fatal(err)
	}
	source := input.Evidence.WrapUp.Git.SourceCommit
	own := strings.Repeat("e", 40)
	for key, move := range map[string]api.Move{
		"own-final-commit":           {DeliveryCommit: own},
		"integration-as-disposition": {DeliveryCommit: source, Disposition: &input.Evidence.WrapUp.Artifact},
	} {
		move.State, move.Result, move.Authorization = "done", "completed", prepared.Authorization
		_, err := p.Move(ctx, "complete-"+key, member.TaskID, move, &proof)
		refusal := apiError(t, err)
		if refusal.Code != api.CodeBoardRejected || refusal.BoardCode != "board.dispatch_evidence_invalid" || !strings.Contains(refusal.Message, "--delivery-commit "+source) {
			t.Fatalf("%s: %+v", key, refusal)
		}
		if card, err := p.Show(ctx, member.TaskID); err != nil || card.State != "working" {
			t.Fatalf("%s: card after the refusal: %+v %v", key, card, err)
		}
	}
	done, err := p.Move(ctx, "complete-source", member.TaskID, api.Move{State: "done", Result: "completed", Authorization: prepared.Authorization, DeliveryCommit: source}, &proof)
	if err != nil || done.State != "done" {
		t.Fatalf("completion with the source commit: %+v %v", done, err)
	}
}

func TestIntegrationFactsRefuseADoneStandaloneCardWithoutDelivery(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	member, grant := integrationTask(t, f, p, "host-a", "done-standalone")
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	integration := integrate(t, p, integrationInput(t, p, member, grant.Claim.ExecutionID, "done-standalone-integration"), "done-standalone", proof)
	current, err := p.Show(ctx, member.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	input := wrapUpRound(t, p, member, integration, "done-standalone-round")
	prepared, err := p.DispatchAction(ctx, "prepare-done-standalone", member.TaskID, "prepare", api.DispatchCommand{Input: &input, CardRevision: current.Revision}, proof)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := p.Move(ctx, "accept-done-standalone", member.TaskID, api.Move{State: "working", Authorization: prepared.Authorization}, &proof); err != nil {
		t.Fatal(err)
	}
	done, err := p.Move(ctx, "complete-done-standalone", member.TaskID, api.Move{State: "done", Result: "completed", Authorization: prepared.Authorization, DeliveryCommit: member.DeliveryCommit}, &proof)
	if err != nil || done.State != "done" {
		t.Fatalf("completion: %+v %v", done, err)
	}
	request := integrationInput(t, p, member, grant.Claim.ExecutionID, "done-standalone-again")
	request.Members = []api.IntegrationMember{{TaskID: member.TaskID, Revision: done.Revision, Generation: member.Generation}}
	err = f.srv.IntegrationFacts(p.ID(), request)
	if !api.IsCode(err, api.CodeEvidenceIncomplete) || !strings.Contains(err.Error(), "a remaining member has no frozen delivery") {
		t.Fatalf("service refusal: %v", err)
	}
}

func TestDispatchClockBoundaryMatchesServerOptionsNow(t *testing.T) {
	f := newFixture(t)
	p := f.project("host-a")
	ctx := t.Context()
	member, grant := integrationTaskPlan(t, f, p, "host-a", "clock-boundary", strings.Repeat("b", 40), strings.Repeat("b", 40), true,
		api.StartInput{Session: "claude clock-boundary", Window: "tmux:$1:@1:%1"})
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	integ := integrate(t, p, integrationInput(t, p, member, grant.Claim.ExecutionID, "clock-integ"), "clock-integ", proof)

	syncIn1 := board.DispatchInput{
		ID:        "clock-sync-expired",
		TaskID:    member.TaskID,
		Kind:      "sync",
		Message:   "Sync at exact injected server clock deadline",
		Base:      member.DeliveryCommit,
		CreatedAt: f.clock.now(),
		ConfirmBy: f.clock.now().Add(120 * time.Second),
	}
	round1, err := p.DispatchAction(ctx, "clock-prep-1", member.TaskID, "prepare", api.DispatchCommand{Input: &syncIn1, CardRevision: member.Revision}, proof)
	if err != nil {
		t.Fatalf("prepare sync 1: %v", err)
	}
	f.clock.advance(120 * time.Second)
	_, err = p.Move(ctx, "clock-accept-at-deadline", member.TaskID, api.Move{State: "working", Authorization: round1.Authorization}, &proof)
	if e := apiError(t, err); e.Code != api.CodeBoardRejected || e.BoardCode != "board.dispatch_conflict" {
		t.Fatalf("expected exact-deadline refusal at t+120s, got %+v", e)
	}
	if _, err := p.DispatchAction(ctx, "clock-end-1", member.TaskID, "end", api.DispatchCommand{
		DispatchID: syncIn1.ID, Revision: round1.Revision, State: board.DispatchFailed, Reason: "expired at boundary",
	}, proof); err != nil {
		t.Fatal(err)
	}

	card2, err := p.Show(ctx, member.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	wrapIn := wrapUpRound(t, p, member, integ, "clock-wrap-1")
	wrapRound, err := p.DispatchAction(ctx, "clock-prep-wrap", member.TaskID, "prepare", api.DispatchCommand{Input: &wrapIn, CardRevision: card2.Revision}, proof)
	if err != nil {
		t.Fatal(err)
	}
	card3, err := p.Show(ctx, member.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	staleExit := board.WrapUpExitEvidence{
		Outcome: "stopped", CardRevision: card3.Revision, ObservedAt: f.clock.now().Add(-31 * time.Second),
		Session: board.MetadataFrom(card3.Text, board.FieldSession), Window: board.MetadataFrom(card3.Text, board.FieldWindow),
		Owner: board.MetadataFrom(card3.Text, board.FieldOwner), StartedAt: board.MetadataFrom(card3.Text, board.FieldStartedAt),
	}
	if _, err := p.DispatchAction(ctx, "clock-wrap-stale", member.TaskID, "authorize-wrap-up", api.DispatchCommand{
		DispatchID: wrapIn.ID, Revision: wrapRound.Revision, Exit: &staleExit, Author: "coordinator", Reason: "stale",
	}, proof); !api.IsCode(err, api.CodeBoardRejected) {
		t.Fatalf("expected stale exit relative to server clock refused, got %v", err)
	}
	futureExit := staleExit
	futureExit.ObservedAt = f.clock.now().Add(time.Second)
	if _, err := p.DispatchAction(ctx, "clock-wrap-future", member.TaskID, "authorize-wrap-up", api.DispatchCommand{
		DispatchID: wrapIn.ID, Revision: wrapRound.Revision, Exit: &futureExit, Author: "coordinator", Reason: "future",
	}, proof); !api.IsCode(err, api.CodeBoardRejected) {
		t.Fatalf("expected future exit relative to server clock refused, got %v", err)
	}
	freshExit := staleExit
	freshExit.ObservedAt = f.clock.now()
	granted, err := p.DispatchAction(ctx, "clock-wrap-fresh", member.TaskID, "authorize-wrap-up", api.DispatchCommand{
		DispatchID: wrapIn.ID, Revision: wrapRound.Revision, Exit: &freshExit, Author: "coordinator", Reason: "fresh",
	}, proof)
	if err != nil || granted.WrapUpAuthority == nil {
		t.Fatalf("expected fresh exit relative to server clock accepted: %+v %v", granted, err)
	}
	if !granted.WrapUpAuthority.ConfirmBy.Equal(f.clock.now().Add(120 * time.Second)) {
		t.Fatalf("expected wrap-up authority ConfirmBy on server clock, got %v want %v", granted.WrapUpAuthority.ConfirmBy, f.clock.now().Add(120*time.Second))
	}
	f.clock.advance(119 * time.Second)
	if _, err := p.Move(ctx, "clock-accept-before-deadline", member.TaskID, api.Move{State: "working", Authorization: granted.Authorization}, &proof); err != nil {
		t.Fatalf("expected accept at t+119s before ConfirmBy to succeed: %v", err)
	}
}

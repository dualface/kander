package server_test

import (
	"encoding/json"
	"strings"
	"testing"
	"time"
	"unicode/utf8"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestLaunchEvidenceSurvivesServerRestartAndLaterLauncherWrites(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	project := f.project("host-a")
	card := todoTask(t, project, "restart-start-cursor")
	grant, err := project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "restart-launch", Owner: "codex", Start: &api.StartInput{Session: "codex durable-session", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	state, err := project.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.False(t, err != nil || state.Standing.Evidence, "initial state: %+v %v", state, err)

	card, err = project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionWindow, Window: "tmux:$1:@1:%2"}, proof)
	testassert.NoErr(t, err)

	state, err = project.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.False(t, err != nil || state.Standing.Evidence, "own window write counted as executor evidence: %+v %v", state, err)
	testassert.NoErr(t, testassert.ErrOf(project.PutDocument(t.Context(), "executor-progress", card.TaskID, api.Document{Path: "progress.md", Text: "Executor has started author work", ExpectedRevision: card.Revision}, &proof)))

	f.stop()
	f = start(t, f.dir, f.clock)
	project = f.project("host-a")
	state, err = project.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.False(t, err != nil || !state.Standing.Evidence, "restart erased executor evidence: %+v %v", state, err)
	testassert.NoErr(t, testassert.ErrOf(project.Execution(t.Context(), "late-launcher-fact", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionWindow, Window: "tmux:$1:@1:%3"}, proof)))

	f.stop()
	f = start(t, f.dir, f.clock)
	project = f.project("host-a")
	state, err = project.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.False(t, err != nil || !state.Standing.Evidence, "own later write erased latched evidence: %+v %v", state, err)

	_, err = project.Execution(t.Context(), "unsafe-rollback", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionRollback}, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	testassert.NoErr(t, testassert.ErrOf(project.Execution(t.Context(), "record-unresolved", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionUnresolve, Reason: "late launch failed after executor progress"}, proof)))

	state, err = project.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.False(t, err != nil || state.Record.Status != board.ExecutionUnresolved, "unresolved state: %+v %v", state, err)

	progress, err := project.Document(t.Context(), card.TaskID, "progress.md")
	testassert.False(t, err != nil || !strings.Contains(progress.Text, "Executor has started"), "progress lost: %+v %v", progress, err)

	adopt := api.ExecutionUpdate{Action: api.ExecutionAdopt, Decision: "explicit adoption fixture", ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Presence: &api.AgentObservation{Status: "alive", ObservedAt: time.Now().Add(24 * time.Hour)}}

	bad := adopt
	bad.ObservationTicket += "forged"
	_, err = project.Execution(t.Context(), "forged-observation", card.TaskID, bad, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	f.clock.advance(31 * time.Second)
	_, err = project.Execution(t.Context(), "stale-observation", card.TaskID, adopt, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	state, err = project.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.NoErr(t, err)

	adopt.ObservationTicket = state.ObservationTicket
	testassert.NoErr(t, testassert.ErrOf(project.Execution(t.Context(), "confirmed-adoption", card.TaskID, adopt, proof)))

	state, err = project.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.False(t, err != nil || state.Record.Status != board.ExecutionRunning, "adopted state: %+v %v", state, err)
}

func TestRestartedLauncherWithoutExecutorEvidenceCanRollback(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	project := f.project("host-a")
	card := todoTask(t, project, "restart-clean-launch")
	grant, err := project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "clean-launch", Owner: "codex", Start: &api.StartInput{Session: "codex pending-session", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	f.stop()
	f = start(t, f.dir, f.clock)
	project = f.project("host-a")
	state, err := project.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.False(t, err != nil || state.Standing.Evidence, "clean restart state: %+v %v", state, err)

	rolled, err := project.Execution(t.Context(), "rollback-once", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionRollback}, proof)
	testassert.False(t, err != nil || rolled.State != "todo" || rolled.Claim == nil || rolled.Claim.Status != api.ClaimReleased, "rollback: %+v %v", rolled, err)

	replay, err := project.Execution(t.Context(), "rollback-once", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionRollback}, proof)
	testassert.False(t, err != nil || replay.Revision != rolled.Revision, "rollback replay: %+v %v", replay, err)
}

func TestExecutionWorkspaceAcceptsTheCurrentAndTheLegacyTaskBranch(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	project := f.project("host-a")
	for name, branch := range map[string]func(project, task string, generation uint64) string{"current": api.ExecutionBranch, "legacy": api.LegacyExecutionBranch} {
		card := todoTask(t, project, name+"-task-branch")
		grant, err := project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: name + "-branch", Owner: "codex", Start: &api.StartInput{Session: "codex session", Window: "tmux:$1:@1:%1"}})
		testassert.NoErr(t, err)

		proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
		want := branch(project.ID(), card.TaskID, grant.Claim.Generation)
		recorded, err := project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionWorkspace, Branch: want, ExpectedRevision: grant.Task.Revision}, proof)
		testassert.NoErr(t, err, "%s name %q refused: %v", name, want, err)
		testassert.Contains(t, recorded.Text, "- TASK_BRANCH: "+want+"\n", "%s name is not recorded on the card:\n%s", name, recorded.Text)
	}
}

func TestExecutionWorkspaceRefusesAnotherGenerationTaskOrProject(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	project := f.project("host-a")
	card := todoTask(t, project, "refused-task-branch")
	grant, err := project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "refused-branch", Owner: "codex", Start: &api.StartInput{Session: "codex session", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	generation, id := grant.Claim.Generation, project.ID()
	for name, branch := range map[string]string{
		"current, other generation": api.ExecutionBranch(id, card.TaskID, generation+1),
		"current, other task":       api.ExecutionBranch(id, "20261118-other-task", generation),
		"current, other project":    api.ExecutionBranch("p-other", card.TaskID, generation),
		"legacy, other generation":  api.LegacyExecutionBranch(id, card.TaskID, generation+1),
		"legacy, other task":        api.LegacyExecutionBranch(id, "20261118-other-task", generation),
		"legacy, other project":     api.LegacyExecutionBranch("p-other", card.TaskID, generation),
		"empty":                     "",
	} {
		t.Run(name, func(t *testing.T) {
			_, err := project.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionWorkspace, Branch: branch, ExpectedRevision: grant.Task.Revision}, proof)
			expectCode(t, err, api.CodeEvidenceIncomplete)
		})
	}
}

func TestExecutionRollbackReasonIsOptionalSanitizedAndBounded(t *testing.T) {
	t.Parallel()

	cut := " bearer example123"
	prefix := "launch.example (prompt): "
	bounded := issue.SanitizeWithin(prefix+strings.Repeat("x", 297-len(prefix)-len(cut))+cut+" rejected", 300)
	for _, reason := range []string{"", "launch.pane_ready_timeout (rename-complete): timed out", "\x1b[31mtoken=abcdef123456\x1b[0m\x00 " + strings.Repeat("界", 150), strings.Repeat("x", 400), bounded} {
		t.Run(reason[:min(len(reason), 20)], func(t *testing.T) {
			f := newFixture(t)
			p := f.project("host")
			card := todoTask(t, p, "rollback-reason")
			info, err := p.Info(t.Context())
			testassert.NoErr(t, err)

			grant, err := p.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host", ExecutionID: "launch", Owner: "codex", Start: &api.StartInput{Session: "codex pending", Window: "tmux:$1:@1:%1"}})
			testassert.NoErr(t, err)

			proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
			testassert.NoErr(t, testassert.ErrOf(p.Execution(t.Context(), "rollback", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionRollback, Reason: reason}, proof)))

			var record board.ExecutionRecord
			var found bool
			err = board.WithReadOnlySnapshot(info.BoardPath, func(r *board.ReadTx) error {
				var e error
				record, found, e = r.CurrentExecutionFull(card.TaskID)
				return e
			})
			testassert.False(t, err != nil || !found || record.Status != board.ExecutionRolledBack, "rolled record: %+v %t %v", record, found, err)
			testassert.False(t, len(record.Failure) > 300 || !utf8.ValidString(record.Failure) || strings.ContainsAny(record.Failure, "\x1b\x00") || strings.Contains(record.Failure, "abcdef123456"), "unsafe failure: %q", record.Failure)
			testassert.False(t, len(reason) > 300 && !strings.HasSuffix(record.Failure, "..."), "lost truncation marker: %q", record.Failure)
			testassert.False(t, reason == "" && record.Failure != "", "old client: %q", record.Failure)
			testassert.False(t, strings.HasPrefix(reason, "launch.") && record.Failure != reason, "lost reason: %q", record.Failure)
		})
	}
}

func TestLiveHolderCanRestartOnlyItsFreshlyStoppedExecutor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	card := todoTask(t, a, "owned-restart")
	grant, err := a.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "first-executor", Owner: "claude", Start: &api.StartInput{Session: "claude original", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(a.Execution(t.Context(), "", card.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof)))
	testassert.NoErr(t, testassert.ErrOf(a.ObserveAgent(t.Context(), "stopped", card.TaskID, api.AgentObservation{Status: "stopped"}, proof)))

	state, err := a.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.False(t, err != nil || state.Task.Claim.Status != api.ClaimActive, "presence ended the task lease: %+v %v", state, err)

	input := api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "second-executor", Owner: "claude", Decision: "holder explicitly restarts the stopped executor", ExpectedGeneration: grant.Claim.Generation, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, PreviousPresence: &api.AgentObservation{Status: "stopped"}, Start: &api.StartInput{Session: "claude continued", Window: "tmux:$2:@2:%2"}}
	_, err = b.Handoff(t.Context(), "foreign-restart", card.TaskID, input, proof)
	expectCode(t, err, api.CodeHeldByOther)
	alive := input
	alive.PreviousPresence = &api.AgentObservation{Status: "alive"}
	_, err = a.Handoff(t.Context(), "alive-restart", card.TaskID, alive, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	f.clock.advance(31 * time.Second)
	_, err = a.Handoff(t.Context(), "stale-proof", card.TaskID, input, proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	state, err = a.ExecutionState(t.Context(), card.TaskID, proof)
	testassert.NoErr(t, err)

	input.ObservationTicket = state.ObservationTicket
	next, err := a.Handoff(t.Context(), "owned-restart", card.TaskID, input, proof)
	testassert.False(t, err != nil || next.Claim.Generation != grant.Claim.Generation+1 || next.Claim.ExecutionID != input.ExecutionID, "restart: %+v %v", next, err)

	expectCode(t, testassert.ErrOf(a.Renew(t.Context(), card.TaskID, proof)), api.CodeTakenOver)

	replay, err := a.Handoff(t.Context(), "owned-restart", card.TaskID, input, proof)
	testassert.False(t, err != nil || replay.Token != next.Token || replay.Task.Revision != next.Task.Revision, "handoff replay: %+v %v", replay, err)
}

func TestReviewRuntimeAcceptsLapsedExecution(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	grant, run, proof := prepareRuntime(t, f, p)
	f.clock.advance(91 * time.Second)
	testassert.NoErr(t, testassert.ErrOf(p.ReviewRuntime(t.Context(), "lapsed-finalize", run.RunID, "finalize", runtimeFinalization(run), &proof)), "lapsed writer finalization")

	secret := strings.Repeat("c", 64)
	next := proof
	next.ReviewWriter = secret
	request := api.ReviewPrepare{Input: board.ReviewInput{RunID: "lapsed-run", BatchID: "lapsed-batch", TaskIDs: []string{grant.Task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "/independent/clone", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"}, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}, Originals: map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}, Version: "test", WriterHash: board.ReviewDigest([]byte(secret))}
	raw, err := p.ReviewRuntime(t.Context(), "lapsed-prepare", request.Input.RunID, "prepare", request, &next)
	testassert.NoErr(t, err, "lapsed input preparation")

	var prepared board.ReviewPreparation
	if err := json.Unmarshal(raw, &prepared); err != nil || !prepared.Fresh {
		t.Fatalf("lapsed input preparation: %+v %v", prepared, err)
	}
}

func TestReviewRuntimeInputTakesTheSuccessorGeneration(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	task := todoTask(t, a, "runtime-successor")
	grant, err := claim(t, a, task.TaskID, "host-a")
	testassert.NoErr(t, err)

	f.clock.advance(91 * time.Second)
	next, err := b.Takeover(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "successor", Owner: "codex", ExpectedGeneration: grant.Claim.Generation, Decision: "explicit test takeover"})
	testassert.NoErr(t, err)

	secret := strings.Repeat("d", 64)
	proof := client.Claim{Token: next.Token, Generation: next.Claim.Generation, ReviewWriter: secret}
	request := api.ReviewPrepare{Input: board.ReviewInput{RunID: "successor-run", BatchID: "successor-batch", TaskIDs: []string{task.TaskID}, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "/independent/clone", Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"}, Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"}, Originals: map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")}, Version: "test", WriterHash: board.ReviewDigest([]byte(secret))}
	raw, err := b.ReviewRuntime(t.Context(), "successor-prepare", request.Input.RunID, "prepare", request, &proof)
	testassert.NoErr(t, err)

	var prepared board.ReviewPreparation
	testassert.NoErr(t, json.Unmarshal(raw, &prepared))
	testassert.NoErr(t, testassert.ErrOf(b.ReviewRuntime(t.Context(), "successor-finalize", prepared.Run.RunID, "finalize", runtimeFinalization(prepared.Run), &proof)), "successor finalization")
}

func TestRequestForTakenOverGenerationIsRefused(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	grant, _ := lapsedTask(t, f, a, "request-taken-over")
	id := grant.Task.TaskID
	testassert.NoErr(t, testassert.ErrOf(b.Takeover(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "successor", Owner: "codex", Decision: "user:takeover", ExpectedGeneration: grant.Claim.Generation})))

	_, err := b.CreateRequest(t.Context(), "", id, api.NewCollabRequest{Kind: api.RequestFix, Message: "fix", TargetGeneration: grant.Claim.Generation})
	expectCode(t, err, api.CodeLeaseInvalid)
}

func TestLapsedIntegrationKeepsItsOwner(t *testing.T) {
	t.Parallel()
	r := newIntegrationRig(t, "lapsed-integration")
	ctx := t.Context()
	input := r.input("lapsed-execution")
	var grant api.IntegrationGrant
	r.claim("lapsed-claim", input, &grant)
	proof := client.Claim{Token: grant.Token, Generation: grant.Integration.Generation}
	id := grant.Integration.ID
	r.f.clock.advance(91 * time.Second)
	if view, err := r.a.Integration(ctx, id); err != nil || view.Status != api.ClaimLapsed {
		t.Fatalf("view of a lapsed integration: %+v %v", view.Status, err)
	}
	if actor, err := r.a.Show(ctx, r.member.TaskID); err != nil || actor.Claim == nil || actor.Claim.Status != api.ClaimLapsed {
		t.Fatalf("the actor did not lapse: %+v %v", actor.Claim, err)
	}
	testassert.NoErr(t, testassert.ErrOf(r.a.RenewIntegration(ctx, id, proof)), "integration renewal before its actor")

	r.f.clock.advance(91 * time.Second)
	pushing := r.command(proof, grant.Integration.Revision, "pushing")
	pushing.ObservedTarget = input.ExpectedTarget
	testassert.NoErr(t, testassert.ErrOf(r.a.IntegrationAction(ctx, "", id, pushing, proof)), "lapsed push intent")

	r.f.clock.advance(91 * time.Second)
	confirm := r.command(proof, grant.Integration.Revision+1, "confirm")
	confirm.ObservedTarget, confirm.ObservedAt = input.Commit, time.Now().UTC()
	confirm.Edges = []api.IntegrationEdge{{Ancestor: input.Commit, Descendant: input.Commit}}
	testassert.NoErr(t, testassert.ErrOf(r.a.IntegrationAction(ctx, "", id, confirm, proof)), "lapsed confirmation")
}

func TestStartupExtendsIntegrationLease(t *testing.T) {
	t.Parallel()
	r := newIntegrationRig(t, "startup-integration")
	ctx := t.Context()
	other, otherGrant := integrationTask(t, r.f, r.b, "host-b", "startup-integration-other")
	var grant api.IntegrationGrant
	r.claim("startup-claim", r.input("startup-execution"), &grant)
	dir, clock := r.f.dir, r.f.clock
	r.f.stop()
	clock.advance(10 * time.Minute)
	f := start(t, dir, clock)
	a, b := f.project("host-a"), f.project("host-b")
	rival := integrationInput(t, b, other, otherGrant.Claim.ExecutionID, "rival-execution")
	_, err := b.ClaimIntegration(ctx, "", rival, client.Claim{Token: otherGrant.Token, Generation: otherGrant.Claim.Generation})
	expectCode(t, err, api.CodeLeaseActive)
	testassert.NoErr(t, testassert.ErrOf(a.RenewIntegration(ctx, grant.Integration.ID, client.Claim{Token: grant.Token, Generation: grant.Integration.Generation})), "integration renewal after restart")
}

func TestIntegrationContributorStanding(t *testing.T) {
	t.Parallel()
	r := newIntegrationRig(t, "contributor-standing")
	ctx := t.Context()
	r.f.clock.advance(91 * time.Second)
	var grant api.IntegrationGrant
	r.claim("lapsed-contributor", r.input("lapsed-contributor"), &grant)

	s := newIntegrationRig(t, "contributor-taken-over")
	s.f.clock.advance(91 * time.Second)
	next, err := s.b.Takeover(ctx, "", s.member.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "contributor-successor", Owner: "codex", Decision: "user:takeover", ExpectedGeneration: s.task.Claim.Generation})
	testassert.NoErr(t, err)

	member := s.member
	member.Revision, member.Generation = next.Task.Revision, next.Claim.Generation
	input := integrationInput(t, s.b, member, next.Claim.ExecutionID, "taken-over-contributor")
	_, err = s.b.ClaimIntegration(ctx, "", input, client.Claim{Token: next.Token, Generation: next.Claim.Generation})
	expectCode(t, err, api.CodeEvidenceIncomplete)
}

func lapsedTask(t *testing.T, f *fixture, p *client.Project, slug string) (api.ClaimGrant, client.Claim) {
	t.Helper()
	task := todoTask(t, p, slug)
	grant, err := claim(t, p, task.TaskID, "host-a")
	testassert.NoErr(t, err)

	f.clock.advance(91 * time.Second)
	return grant, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
}

func TestLapsedClaimKeepsItsHolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.project("host-a")
	grant, own := lapsedTask(t, f, a, "lapsed-holder")
	id := grant.Task.TaskID
	shown, err := a.Show(t.Context(), id)
	testassert.False(t, err != nil || shown.Claim == nil || shown.Claim.Status != api.ClaimLapsed, "show of a lapsed lease: %+v %v", shown.Claim, err)

	list, err := a.List(t.Context(), "working")
	testassert.False(t, err != nil || len(list.Tasks) != 1 || list.Tasks[0].Claim == nil || list.Tasks[0].Claim.Status != api.ClaimLapsed, "list of a lapsed lease: %+v %v", list.Tasks, err)
	testassert.NoErr(t, testassert.ErrOf(a.PutDocument(t.Context(), "", id, api.Document{Path: "report.md", Text: "written while lapsed", ExpectedRevision: shown.Revision}, &own)), "lapsed holder write")

	renewed, err := a.Renew(t.Context(), id, own)
	testassert.False(t, err != nil || renewed.Claim.Generation != grant.Claim.Generation || renewed.Claim.Status != api.ClaimActive, "lapsed holder renewal: %+v %v", renewed.Claim, err)
}

func TestLapsedClaimTerminationKeepsItsHolder(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	grant, own := lapsedTask(t, f, a, "lapsed-termination")
	id := grant.Task.TaskID
	foreign, err := claim(t, b, todoTask(t, b, "lapsed-termination-other").TaskID, "host-b")
	testassert.NoErr(t, err)

	stop := api.Move{State: "archived", Result: "cancelled", Reason: "stopped", Decision: "user:stop"}
	_, err = b.Move(t.Context(), "", id, stop, &client.Claim{Token: foreign.Token, Generation: grant.Claim.Generation})
	expectCode(t, err, api.CodeHeldByOther)
	testassert.NoErr(t, testassert.ErrOf(a.Move(t.Context(), "", id, stop, &own)), "lapsed holder termination")
}

func TestLapsedHolderReleases(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.project("host-a")
	grant, own := lapsedTask(t, f, a, "lapsed-release")
	id := grant.Task.TaskID
	state, err := a.ExecutionState(t.Context(), id, own)
	testassert.NoErr(t, err)

	release := api.ExecutionUpdate{Action: api.ExecutionRelease, ExpectedRevision: state.Task.Revision, ObservationTicket: state.ObservationTicket, Decision: "user:release", Presence: &api.AgentObservation{Status: "stopped"}}
	testassert.NoErr(t, testassert.ErrOf(a.Execution(t.Context(), "", id, release, own)), "lapsed holder release")

	if shown, err := a.Show(t.Context(), id); err != nil || shown.Claim == nil || shown.Claim.Status != api.ClaimLost {
		t.Fatalf("released lease: %+v %v", shown.Claim, err)
	}
}

func TestTakenOverAnswerOutlivesTheSuccessor(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	grant, own := lapsedTask(t, f, a, "taken-over")
	id := grant.Task.TaskID
	next, err := b.Takeover(t.Context(), "", id, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "successor", Owner: "codex", Decision: "user:takeover", ExpectedGeneration: grant.Claim.Generation})
	testassert.False(t, err != nil || next.Claim.Generation != grant.Claim.Generation+1, "takeover of a lapsed lease: %+v %v", next.Claim, err)

	successor := client.Claim{Token: next.Token, Generation: next.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(b.Move(t.Context(), "", id, api.Move{State: "archived", Result: "cancelled", Reason: "done elsewhere", Decision: "user:stop"}, &successor)))

	_, err = a.Renew(t.Context(), id, own)
	expectCode(t, err, api.CodeTakenOver)
}

func TestStartupExtendsTaskAndGroupLeases(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a := f.project("host-a")
	task := todoTask(t, a, "startup-task")
	grant, err := claim(t, a, task.TaskID, "host-a")
	testassert.NoErr(t, err)

	request := groupRequest(t, a)
	group := request.Request.GroupID
	coordinator, err := a.ClaimGroup(t.Context(), "", group, request, nil)
	testassert.NoErr(t, err)

	dir, clock := f.dir, f.clock
	f.stop()
	clock.advance(10 * time.Minute)
	f = start(t, dir, clock)
	a, b := f.project("host-a"), f.project("host-b")

	_, err = b.Takeover(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "early", Owner: "codex", Decision: "user:takeover", ExpectedGeneration: grant.Claim.Generation})
	expectCode(t, err, api.CodeLeaseActive)
	take := request
	take.ExecutionID, take.ExpectedGeneration, take.Decision = "early-coordinator", coordinator.Claim.Generation, "user:takeover"
	_, err = b.ClaimGroup(t.Context(), "", group, take, nil)
	expectCode(t, err, api.CodeLeaseActive)

	renewed, err := a.Renew(t.Context(), task.TaskID, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})
	testassert.False(t, err != nil || renewed.Claim.Generation != grant.Claim.Generation, "task renewal after restart: %+v %v", renewed.Claim, err)

	group2, err := a.RenewGroup(t.Context(), group, client.Claim{Token: coordinator.Token, Generation: coordinator.Claim.Generation})
	testassert.False(t, err != nil || group2.Claim.Generation != coordinator.Claim.Generation, "group renewal after restart: %+v %v", group2.Claim, err)
}

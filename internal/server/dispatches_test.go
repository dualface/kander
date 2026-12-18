package server_test

import (
	"errors"
	"net/http"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/board/boardtest"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestTaskIndexAfterDispatchReauthorization(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	task := withTaskBranch(t, p, todoTask(t, p, "indexed-sync"))
	grant, err := claim(t, p, task.TaskID, "host-a")
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	input := board.DispatchInput{ID: "indexed-sync", TaskID: task.TaskID, Kind: "sync", Message: "Synchronize the branch", Base: strings.Repeat("a", 40)}
	round, err := p.DispatchAction(t.Context(), "", task.TaskID, "prepare", api.DispatchCommand{Input: &input, CardRevision: grant.Task.Revision}, proof)
	testassert.NoErr(t, err)

	renewed, err := p.DispatchAction(t.Context(), "", task.TaskID, "reauthorize", api.DispatchCommand{DispatchID: input.ID, Revision: round.Revision}, proof)
	testassert.False(t, err != nil || renewed.Authorization.Epoch != round.Authorization.Epoch+1, "reauthorized: %+v %v", renewed, err)
}

func TestTaskIndexAfterDispatchSettlement(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	task := withTaskBranch(t, p, todoTask(t, p, "indexed-settlement"))
	grant, err := claim(t, p, task.TaskID, "host-a")
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	input := board.DispatchInput{ID: "indexed-settlement", TaskID: task.TaskID, Kind: "sync", Message: "Synchronize the branch", Base: strings.Repeat("a", 40)}
	round, err := p.DispatchAction(t.Context(), "", task.TaskID, "prepare", api.DispatchCommand{Input: &input, CardRevision: grant.Task.Revision}, proof)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.Move(t.Context(), "", task.TaskID, api.Move{State: "working", Authorization: round.Authorization}, &proof)))

	commit := strings.Repeat("b", 40)
	stageDelivery(t, p, grant, commit)
	reviewed, err := p.Move(t.Context(), "", task.TaskID, api.Move{State: "review", DeliveryCommit: commit, Authorization: round.Authorization}, &proof)
	testassert.NoErr(t, err)

	completed, err := p.Dispatch(t.Context(), task.TaskID, input.ID)
	testassert.NoErr(t, err)

	settled, err := p.DispatchAction(t.Context(), "", task.TaskID, "settle", api.DispatchCommand{DispatchID: input.ID, Revision: completed.Revision}, proof)
	testassert.False(t, err != nil || settled.Settlement == nil || settled.Settlement.CardRevision != reviewed.Revision+1, "settlement: %+v %v", settled, err)
}

func TestDispatchServiceKeepsOwnershipAndBusinessEpochAsSeparateFences(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	task := todoTask(t, a, "remote-dispatch")
	grant, err := a.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: "dispatch-execution", Owner: "codex", Start: &api.StartInput{Session: "codex dispatch-session", Window: "tmux:$1:@1:%1"}})
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	task, err = a.Execution(t.Context(), "", task.TaskID, api.ExecutionUpdate{Action: api.ExecutionConfirm}, proof)
	testassert.NoErr(t, err)

	text := strings.Replace(task.Text, "- TASK_BRANCH:", "- TASK_BRANCH: remote-dispatch-branch", 1)
	task, err = a.PutDocument(t.Context(), "task-branch", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, &proof)
	testassert.NoErr(t, err)

	input := board.DispatchInput{ID: "sync-round", TaskID: task.TaskID, Kind: "sync", Message: "Synchronize the verified target commit", Base: strings.Repeat("a", 40)}
	request := api.DispatchCommand{Input: &input, CardRevision: task.Revision}
	_, err = b.DispatchAction(t.Context(), "foreign-prepare", task.TaskID, "prepare", request, client.Claim{})
	expectCode(t, err, api.CodeHeldByOther)
	prepared, err := a.DispatchAction(t.Context(), "prepare-round", task.TaskID, "prepare", request, proof)
	testassert.False(t, err != nil || prepared.State != board.DispatchPrepared, "prepare: %+v %v", prepared, err)

	snapshot, err := a.Show(t.Context(), task.TaskID)
	testassert.NoErr(t, err)

	attempt, err := a.DispatchAction(t.Context(), "attempt", task.TaskID, "attempt", api.DispatchCommand{DispatchID: prepared.Input.ID, Revision: prepared.Revision, CardRevision: snapshot.Revision}, proof)
	testassert.False(t, err != nil || attempt.State != board.DispatchUnknown || attempt.Attempts != 1, "attempt: %+v %v", attempt, err)

	_, err = a.Move(t.Context(), "wrong-business-epoch", task.TaskID, api.Move{State: "working", Authorization: board.ExecutionAuthorization{DispatchID: prepared.Input.ID, Epoch: prepared.Authorization.Epoch + 1}}, &proof)
	expectCode(t, err, api.CodeBoardRejected)
	working, err := a.Move(t.Context(), "accept", task.TaskID, api.Move{State: "working", Authorization: prepared.Authorization}, &proof)
	testassert.NoErr(t, err)
	testassert.False(t, working.MoveReceipt == nil || working.MoveReceipt.Replayed || working.MoveReceipt.Dispatch == nil || working.MoveReceipt.Dispatch.State != board.DispatchAccepted, "accepted receipt: %+v", working.MoveReceipt)

	replayedMove, err := a.Move(t.Context(), "accept-again", task.TaskID, api.Move{State: "working", Authorization: prepared.Authorization}, &proof)
	testassert.False(t, err != nil || replayedMove.MoveReceipt == nil || !replayedMove.MoveReceipt.Replayed || replayedMove.Revision != working.Revision, "move replay: %+v %v", replayedMove, err)

	document := api.Document{Path: "progress.md", Text: "Verified synchronization facts", ExpectedRevision: working.Revision}
	_, err = a.PutDocument(t.Context(), "missing-epoch", task.TaskID, document, &proof)
	expectCode(t, err, api.CodeBoardRejected)
	document.Authorization = prepared.Authorization
	testassert.NoErr(t, testassert.ErrOf(a.PutDocument(t.Context(), "author-progress", task.TaskID, document, &proof)))

	stageDelivery(t, a, grant, strings.Repeat("b", 40))
	reviewed, err := a.Move(t.Context(), "complete", task.TaskID, api.Move{State: "review", DeliveryCommit: strings.Repeat("b", 40), Authorization: prepared.Authorization}, &proof)
	testassert.NoErr(t, err)

	historical, err := a.Move(t.Context(), "accept", task.TaskID, api.Move{State: "working", Authorization: prepared.Authorization}, &proof)
	testassert.False(t, err != nil || historical.MoveReceipt == nil || historical.MoveReceipt.Dispatch == nil || historical.MoveReceipt.Replayed || historical.MoveReceipt.Dispatch.State != board.DispatchAccepted || historical.Revision != working.Revision, "historical move receipt changed: %+v %v", historical, err)

	completed, err := a.Dispatch(t.Context(), task.TaskID, input.ID)
	testassert.False(t, err != nil || completed.State != board.DispatchCompleted || completed.Completed == nil || completed.Completed.CardRevision != reviewed.Revision, "business completion: %+v %v", completed, err)

	replay, err := a.DispatchAction(t.Context(), "prepare-round", task.TaskID, "prepare", request, proof)
	testassert.False(t, err != nil || replay.State != board.DispatchPrepared || replay.Revision != prepared.Revision, "prepare retry did not return its original transaction result")

	f.clock.advance(91 * time.Second)
	successor, err := b.Takeover(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "dispatch-successor", Owner: "codex", Decision: "explicit takeover fixture", ExpectedGeneration: grant.Claim.Generation, Dispatch: &board.DispatchTakeover{Authorization: completed.Authorization, Revision: completed.Revision, Mode: "settle-completed"}})
	testassert.NoErr(t, err)

	nextProof := client.Claim{Token: successor.Token, Generation: successor.Claim.Generation}
	_, err = a.DispatchAction(t.Context(), "late-settlement", task.TaskID, "settle", api.DispatchCommand{DispatchID: input.ID, Revision: completed.Revision}, proof)
	expectCode(t, err, api.CodeTakenOver)

	settled, err := b.Dispatch(t.Context(), task.TaskID, input.ID)
	testassert.False(t, err != nil || settled.Settlement == nil || settled.Settlement.CardRevision != successor.Task.Revision, "handoff did not atomically settle completed work: %+v %v", settled, err)

	_, err = b.PutDocument(t.Context(), "successor-record", task.TaskID, api.Document{Path: "handoff.md", Text: "Successor inspected completed work without repeating it", ExpectedRevision: successor.Task.Revision}, &nextProof)
	testassert.NoErr(t, err)
}

func TestDispatchShowPointsAtTheProposalOfAMissingDispatch(t *testing.T) {
	m := newReviewMember(t, "show-proposal")
	if _, err := m.holder.Dispatch(t.Context(), m.task, "dispatch-1"); err == nil || !strings.Contains(err.Error(), "dispatch does not exist") || strings.Contains(err.Error(), "kander request show") {
		t.Fatalf("no proposal: %v", err)
	}
	request := m.propose(t, "fix", "proposal-key", "dispatch-1")
	_, err := m.holder.Dispatch(t.Context(), m.task, "dispatch-1")
	testassert.False(t, err == nil || !strings.Contains(err.Error(), "request "+request.ID+" proposed it") || !strings.Contains(err.Error(), "kander request show "+m.task+" "+request.ID), "with a proposal: %v", err)

	if _, err := m.holder.Dispatch(t.Context(), m.task, "dispatch-2"); err == nil || strings.Contains(err.Error(), "kander request show") {
		t.Fatalf("other ID: %v", err)
	}
}

type reviewedHolder struct {
	*preparedHolder
	evidence boardtest.Reviewed
}

func newReviewedHolder(t *testing.T, slug string) *reviewedHolder {
	t.Helper()
	t.Setenv(config.EnvLangCLI, "1")
	t.Setenv(config.EnvLang, "en")
	h := newPreparedHolder(t, slug)
	root, err := h.f.srv.BoardRoot(h.holder.ID())
	testassert.NoErr(t, err)

	evidence := boardtest.ReviewedFinding(t, root, h.task)
	testassert.NoErr(t, h.f.srv.ReconcileIndexForSeed(h.holder.ID()))

	if h.card, err = h.holder.Show(t.Context(), h.task); err != nil {
		t.Fatal(err)
	}
	return &reviewedHolder{preparedHolder: h, evidence: evidence}
}

func (h *reviewedHolder) fixInput(id string, change ...func(*board.DispatchFixBinding)) board.DispatchInput {
	in := h.input(id)
	in.Kind, in.Base, in.Message = "fix", h.evidence.Commit, "Fix the reviewed finding"
	in.Evidence.Fix = &board.DispatchFixBinding{BatchID: h.evidence.BatchID, Findings: []board.DispatchFindingReference{{FindingRef: board.FindingRef{RunID: h.evidence.RunID, FindingID: h.evidence.FindingID}}}}
	for _, c := range change {
		c(in.Evidence.Fix)
	}
	return in
}

func (h *reviewedHolder) sendFix(key string, in board.DispatchInput) (api.CollabRequest, error) {
	return h.sender.CreateRequest(h.f.t.Context(), key, h.task, api.NewCollabRequest{Kind: api.RequestFix, Message: in.Message, Dispatch: &in, CardRevision: h.card.Revision, TargetGeneration: h.grant.Claim.Generation, AcceptWithin: api.DurationOf(120 * time.Second)})
}

func (h *reviewedHolder) requestCount(t *testing.T) int {
	t.Helper()
	requests, err := h.holder.Requests(t.Context(), h.task)
	testassert.NoErr(t, err)

	return len(requests)
}

func apiError(t *testing.T, err error) *api.Error {
	t.Helper()
	var e *api.Error
	testassert.True(t, errors.As(err, &e), "not an API error: %v", err)

	return e
}

func TestFixProposalEvidenceIsCheckedWhenTheProposalIsCreated(t *testing.T) {
	h := newReviewedHolder(t, "fix-proposal-check")
	late := func(f *board.DispatchFixBinding) { f.Findings[0].PreviousRunID = "earlier" }

	_, err := h.sendFix("refused", h.fixInput("fix-first", late))
	refusal := apiError(t, err)
	testassert.False(t, refusal.Code != api.CodeBoardRejected || refusal.BoardCode != "board.dispatch_evidence_invalid" || refusal.Status != http.StatusUnprocessableEntity, "refusal %+v", refusal)

	for _, want := range []string{"2 problem(s):", h.evidence.RunID + "/PM-01: previous_run_id: provided \"earlier\", the run record holds \"\"", "Next step:"} {
		testassert.Contains(t, refusal.Message, want, "refusal lacks %q:\n%s", want, refusal.Message)
	}
	if n := h.requestCount(t); n != 0 {
		t.Fatalf("a refused proposal left %d request(s)", n)
	}

	_, err = h.sendFix("refused", h.fixInput("fix-first", late))
	if replay := apiError(t, err); replay.Message != refusal.Message || replay.BoardCode != refusal.BoardCode {
		t.Fatalf("replay %+v, want %+v", replay, refusal)
	}

	created, err := h.sendFix("corrected", h.fixInput("fix-first"))
	testassert.False(t, err != nil || created.Status != api.RequestOpen || created.Dispatch == nil || created.Dispatch.Kind != "fix", "corrected proposal: %+v %v", created, err)

	if n := h.requestCount(t); n != 1 {
		t.Fatalf("%d request(s) after the corrected proposal", n)
	}
	testassert.NoErr(t, h.prepare("fix-prepare", *created.Dispatch), "prepare of the proposal")
}

func TestFixProposalCheckRunsOnlyForANewFixProposal(t *testing.T) {
	h := newReviewedHolder(t, "fix-proposal-once")
	checked := 0
	t.Cleanup(server.SetFixProposalCheck(func(tx *board.Tx, in board.DispatchInput) error {
		checked++
		return tx.CheckDispatchFixProposal(in)
	}))
	first, err := h.sendFix("fix-key", h.fixInput("fix-once"))
	testassert.False(t, err != nil || checked != 1, "first proposal: %+v %v after %d check(s)", first, err, checked)

	if again, err := h.sendFix("fix-key", h.fixInput("fix-once")); err != nil || again.ID != first.ID || checked != 1 {
		t.Fatalf("replay: %+v %v after %d check(s)", again, err, checked)
	}
	if again, err := h.sendFix("fix-other-key", h.fixInput("fix-once")); err != nil || again.ID != first.ID || checked != 1 {
		t.Fatalf("second creation: %+v %v after %d check(s)", again, err, checked)
	}

	_, err = h.sendFix("fix-mismatch", h.fixInput("fix-once", func(f *board.DispatchFixBinding) { f.BatchID = "no-such-batch" }))
	expectCode(t, err, api.CodeIdempotencyMismatch)
	testassert.False(t, checked != 1 || h.requestCount(t) != 1, "%d check(s), %d request(s)", checked, h.requestCount(t))

	h.propose(t, "sync-key", h.input("sync-proposal"), 120*time.Second)
	h.create(t, "plain-key", api.NewCollabRequest{Kind: api.RequestFix, Message: "fix", TargetGeneration: h.grant.Claim.Generation})
	testassert.Eq(t, checked, 1, "a request without fix evidence was checked: %d", checked)
}

func TestFixProposalCheckFailureIsRetried(t *testing.T) {
	h := newReviewedHolder(t, "fix-proposal-retry")
	restore := server.SetFixProposalCheck(func(*board.Tx, board.DispatchInput) error { return errors.New("read: input/output error") })
	t.Cleanup(restore)
	_, err := h.sendFix("retried", h.fixInput("fix-retried"))
	expectCode(t, err, api.CodeInternal)
	if n := h.requestCount(t); n != 0 {
		t.Fatalf("a failed check left %d request(s)", n)
	}
	restore()
	if created, err := h.sendFix("retried", h.fixInput("fix-retried")); err != nil || created.Status != api.RequestOpen {
		t.Fatalf("retry of the pending key: %+v %v", created, err)
	}
}

func TestFixProposalWithoutABatchNamesTheBatchID(t *testing.T) {
	h := newReviewedHolder(t, "fix-proposal-no-batch")
	_, err := h.sendFix("no-batch", h.fixInput("fix-no-batch", func(f *board.DispatchFixBinding) { f.BatchID = "no-such-batch" }))
	refusal := apiError(t, err)
	testassert.False(t, refusal.BoardCode != "board.dispatch_evidence_invalid" || !strings.Contains(refusal.Message, `batch_id "no-such-batch": no such review batch`), "refusal %+v", refusal)
}

func TestFixOnASupersededRoundNamesTheLaterRun(t *testing.T) {
	h := newReviewedHolder(t, "fix-proposal-superseded")
	proposed, err := h.sendFix("before-successor", h.fixInput("fix-before"))
	testassert.NoErr(t, err)

	root, err := h.f.srv.BoardRoot(h.holder.ID())
	testassert.NoErr(t, err)

	next := boardtest.Successor(t, root, h.task, h.evidence)
	testassert.NoErr(t, h.f.srv.ReconcileIndexForSeed(h.holder.ID()))

	card, err := h.holder.Show(t.Context(), h.task)
	testassert.NoErr(t, err)

	stale := h.prepare("stale-prepare", *proposed.Dispatch)
	expectCode(t, stale, api.CodeRevisionConflict)

	h.card = card
	direct := h.fixInput("fix-direct")
	err = h.prepare("direct-prepare", direct)
	if e := apiError(t, err); e.BoardCode != "board.dispatch_evidence_invalid" || !strings.Contains(e.Message, h.evidence.RunID+"/"+h.evidence.FindingID+": superseded review round; later run(s): "+next.RunID) || strings.Contains(e.Message, "Next step") {
		t.Fatalf("prepare of a superseded round: %+v", e)
	}

	_, err = h.sendFix("after-successor", h.fixInput("fix-after"))
	if e := apiError(t, err); !strings.Contains(e.Message, "later run(s): "+next.RunID) || !strings.Contains(e.Message, "Next step") {
		t.Fatalf("proposal of a superseded round: %+v", e)
	}
}

func stageDelivery(t *testing.T, project *client.Project, grant api.ClaimGrant, commit string) api.DeliveryEvidence {
	t.Helper()
	card, err := project.Show(t.Context(), grant.Task.TaskID)
	testassert.NoErr(t, err)

	value := api.DeliveryEvidence{TaskID: card.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, CardRevision: card.Revision, Commit: commit, Ref: api.DeliveryRef(project.ID(), card.TaskID, grant.Claim.Generation, commit), Remote: "git@example.invalid:demo.git", ObservedAt: time.Now().UTC()}
	value, err = project.PublishDelivery(t.Context(), "", value, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})
	testassert.NoErr(t, err)

	return value
}

func TestDeliveryIsBoundToContentAndExecution(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	a, b := f.project("host-a"), f.project("host-b")
	card := todoTask(t, a, "delivery-fence")
	grant, err := claim(t, a, card.TaskID, "host-a")
	testassert.NoErr(t, err)

	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	commit := "aaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaaa"
	value := stageDelivery(t, a, grant, commit)
	_, err = a.PutDocument(t.Context(), "", card.TaskID, api.Document{Path: "progress.md", Text: "Later content", ExpectedRevision: value.CardRevision}, &proof)
	testassert.NoErr(t, err)

	_, err = a.Move(t.Context(), "stale-delivery", card.TaskID, api.Move{State: "review", DeliveryCommit: commit}, &proof)
	expectCode(t, err, api.CodeEvidenceIncomplete)
	f.clock.advance(91 * time.Second)
	successor, err := b.Takeover(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-b", ExecutionID: "successor", Owner: "codex", Decision: "explicit takeover", ExpectedGeneration: 1})
	testassert.NoErr(t, err)

	_, err = a.PublishDelivery(t.Context(), "late-delivery", value, proof)
	expectCode(t, err, api.CodeTakenOver)

	_, err = b.Move(t.Context(), "old-generation-delivery", card.TaskID, api.Move{State: "review", DeliveryCommit: commit}, &client.Claim{Token: successor.Token, Generation: successor.Claim.Generation})
	expectCode(t, err, api.CodeEvidenceIncomplete)
}

func TestMissingTaskReadsAreNotFound(t *testing.T) {
	t.Parallel()
	f, logs := startLogged(t, &clock{})
	p := f.project("host-a")
	const missing = "20261128-missing-task"
	_, showErr := p.Show(t.Context(), missing)
	_, documentErr := p.Document(t.Context(), missing, "report.md")
	_, decisionsErr := p.Decisions(t.Context(), missing)
	for name, err := range map[string]error{"show": showErr, "document": documentErr, "decisions": decisionsErr} {
		var e *api.Error
		testassert.False(t, !errors.As(err, &e) || e.Code != api.CodeNotFound || e.Status != http.StatusNotFound || e.BoardCode != "board.task_does_not_exist", "%s: %#v", name, err)
	}
	if text := logs.String(); strings.Contains(text, "level=ERROR") || strings.Contains(text, "request failed") {
		t.Fatalf("missing task reads logged an internal failure:\n%s", text)
	}
}

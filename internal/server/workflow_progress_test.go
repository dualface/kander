package server_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestGroupRosterCanExceedIntegrationLimit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	host := f.project("coordinator")

	seed := backlogTask(t, host, "limit-seed", coordGroup)
	root := filepath.Join(t.TempDir(), "kanban")
	for _, st := range board.States {
		testassert.NoErr(t, os.MkdirAll(filepath.Join(root, st), 0o755))
	}
	for i := range 255 {
		dir := filepath.Join(root, "backlog", fmt.Sprintf("20261209-limit-%03d-task", i))
		testassert.NoErr(t, os.Mkdir(dir, 0o700))
		testassert.NoErr(t, os.WriteFile(filepath.Join(dir, "spec.md"), []byte(seed.Text), 0o600))
	}
	imported, err := f.srv.Import("demo", "git@example.invalid:demo.git", root)
	testassert.False(t, err != nil || imported.AddedTasks != 255, "import roster prefix: added=%d err=%v", imported.AddedTasks, err)

	holder := f.project("member")
	last := withTaskBranch(t, holder, todoTask(t, holder, "limit-last", coordGroup))
	memberGrant, err := claim(t, holder, last.TaskID, "member")
	testassert.NoErr(t, err)

	stageDelivery(t, holder, memberGrant, coordTarget)
	ctx := t.Context()
	list, err := host.ListWithOptions(ctx, api.TaskListOptions{Group: coordGroup})
	testassert.False(t, err != nil || len(list.Tasks) != 257, "actual roster: %d tasks, %v", len(list.Tasks), err)

	var ids []string
	var members []api.IntegrationMember

	for _, card := range list.Tasks {
		ids = append(ids, card.TaskID)
		members = append(members, api.IntegrationMember{TaskID: card.TaskID, Revision: max(1, card.Revision)})
	}
	actor := api.GroupClaim{BranchMode: "main-develop", ExecutionID: "fixed-roster-owner", Request: board.CoordinatorClaim{GroupID: coordGroup, Owner: "codex", Token: "fixed-roster", Basis: "deliver all members together", Members: ids}}

	grant, err := host.ClaimGroup(ctx, "", coordGroup, actor, nil)
	testassert.False(t, err != nil || len(grant.Checkpoint.Members) != len(ids), "claim full roster: members=%d err=%v", len(grant.Checkpoint.Members), err)

	target := "refs/heads/v2"
	id := api.IntegrationID(target)
	obs, err := host.IntegrationObservation(ctx, id)
	if err != nil || obs.Integration != nil {
		t.Fatal("expected a fresh target", err)
	}
	input := api.IntegrationRequest{Purpose: "deliver", GroupID: coordGroup, TargetRef: target, ExpectedTarget: coordBase,
		BaseCommit: coordBase, Commit: coordTarget, ExecutionID: "fixed-roster-delivery", ActorExecutionID: actor.ExecutionID,
		ObservationTicket: obs.Ticket, Decision: "deliver the fixed roster", Members: members,
		Containment: api.IntegrationFastForward, Edges: []api.IntegrationEdge{edge(coordBase, coordTarget)}}
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	data, err := json.Marshal(input)
	testassert.NoErr(t, err)

	req := httptest.NewRequestWithContext(ctx, http.MethodPost, "/api/v1/projects/"+host.ID()+"/integrations/"+id+"/claim", bytes.NewReader(data))
	req.Header.Set(api.HeaderProtocol, "7")
	req.Header.Set(api.HeaderClientID, "coordinator")
	req.Header.Set(api.HeaderIdempotencyKey, "legacy-large")
	req.Header.Set(api.HeaderClaimToken, proof.Token)
	req.Header.Set(api.HeaderClaimGen, strconv.FormatUint(proof.Generation, 10))
	resp := httptest.NewRecorder()
	f.http.Config.Handler.ServeHTTP(resp, req)
	var refusal api.Error
	if err := json.Unmarshal(resp.Body.Bytes(), &refusal); err != nil || resp.Code != http.StatusBadRequest ||
		refusal.Code != api.CodeInvalidRequest || !strings.Contains(refusal.Message, "complete member set") {
		t.Fatalf("legacy inline roster: status=%d, refusal=%+v, err=%v", resp.Code, refusal, err)
	}

	_, err = host.ClaimIntegration(ctx, "bounded-large", input, proof)
	testassert.False(t, !api.IsCode(err, api.CodeRevisionConflict) && !api.IsCode(err, api.CodeBoardRejected), "bounded full roster should reach the board checks: %v", err)

	input.Members = members[:256]
	_, err = host.ClaimIntegration(ctx, "", input, proof)
	requireMessageParts(t, err, api.CodeBoardRejected, []string{"group membership changed"}, nil)

	solo := groupDeliverInput(t, holder, "", memberGrant.Claim.ExecutionID, "single-delivery", coordBase, coordTarget, []groupDeliveryMember{{taskID: last.TaskID, delivery: coordTarget}})

	_, err = holder.ClaimIntegration(ctx, "", solo, client.Claim{Token: memberGrant.Token, Generation: memberGrant.Claim.Generation})
	requireMessageParts(t, err, api.CodeEvidenceIncomplete, []string{"belongs to another group"}, nil)
	_, err = holder.TaskIntegration(ctx, last.TaskID)
	expectCode(t, err, api.CodeNotFound)
	after, err := host.IntegrationObservation(ctx, id)
	if err != nil || after.Integration != nil {
		t.Fatal("a refused roster reserved the target", err)
	}
}

func TestWorkflowCancellationReadsAuthorizedResult(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	host := f.project("coordinator")
	for _, tc := range []struct {
		name, result, reference string
		authorized              bool
	}{
		{"cancel", "cancelled", "withdraw-scope", true},
		{"different-result", "wontfix", "withdraw-scope", false},
		{"different-decision", "cancelled", "other-decision", false},
	} {
		t.Run(tc.name, func(t *testing.T) {
			task := backlogTask(t, host, tc.name, coordGroup)
			move := api.Move{State: "archived", Result: tc.result, Reason: "scope withdrawn", Decision: tc.reference}
			testassert.NoErr(t, testassert.ErrOf(host.Move(t.Context(), "", task.TaskID, move, nil)))

			card, err := host.Show(t.Context(), task.TaskID)
			testassert.False(t, err != nil || card.State != "archived", "archive: %s, %v", card.State, err)

			body, ok := board.SectionBody(card.Text, "LIFECYCLE_DECISION")
			testassert.True(t, ok, "missing lifecycle decision")

			lines := strings.Split(strings.TrimSpace(body), "\n")
			var decision struct {
				Reference string `json:"decision_reference"`
				Reason    string `json:"reason"`
			}
			testassert.NoErr(t, json.Unmarshal([]byte(lines[len(lines)-1]), &decision))

			result := board.MetadataFrom(card.Text, board.FieldResult)
			testassert.False(t, result != tc.result || decision.Reference != tc.reference || decision.Reason != move.Reason, "stored result %q, decision %+v", result, decision)

			if got := result == "cancelled" && decision.Reference == "withdraw-scope"; got != tc.authorized {
				t.Fatalf("authorized cancellation: %t", got)
			}
		})
	}
}

func TestExpiredWrapUpCanFinishAgainstOriginalReceipt(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	host := f.project("holder")
	ctx := t.Context()
	member, grant := integrationTask(t, f, host, "holder", "expired-wrap")
	id := member.TaskID
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	receipt := integrate(t, host, integrationInput(t, host, member, grant.Claim.ExecutionID, "original-integration"), "original", proof)
	original, err := host.TaskIntegration(ctx, id)
	if err != nil || original.Request.ExecutionID != receipt.Request.ExecutionID {
		t.Fatal("missing original receipt", err)
	}
	prepare := func(input board.DispatchInput) board.Dispatch {
		t.Helper()
		card, err := host.Show(ctx, id)
		testassert.NoErr(t, err)

		round, err := host.DispatchAction(ctx, "", id, "prepare", api.DispatchCommand{Input: &input, CardRevision: card.Revision}, proof)
		testassert.NoErr(t, err)

		return round
	}

	late := wrapUpRound(t, host, member, receipt, "expired-round")
	late.CreatedAt = f.clock.now().Add(-time.Minute)
	late.ConfirmBy = late.CreatedAt.Add(time.Second)
	expired := prepare(late)
	_, err = host.Move(ctx, "", id, api.Move{State: "working", Authorization: expired.Authorization}, &proof)
	if e := apiError(t, err); e.Code != api.CodeBoardRejected || e.BoardCode != "board.dispatch_conflict" {
		t.Fatalf("late acceptance: %+v", e)
	}
	ended, err := host.DispatchAction(ctx, "", id, "end", api.DispatchCommand{DispatchID: late.ID, Revision: expired.Revision, State: board.DispatchFailed, Reason: "acceptance expired"}, proof)
	testassert.False(t, err != nil || ended.Release == nil || ended.Accepted != nil, "release: %+v %v", ended, err)

	recovered := prepare(wrapUpRound(t, host, member, receipt, "replacement-round"))
	testassert.False(t, recovered.PreviousID != late.ID || recovered.Authorization == expired.Authorization, "expected a new bound round")
	testassert.NoErr(t, testassert.ErrOf(host.Move(ctx, "", id, api.Move{State: "working", Authorization: recovered.Authorization}, &proof)))

	done, err := host.Move(ctx, "", id, api.Move{State: "done", Result: "completed", DeliveryCommit: receipt.Request.Commit, Authorization: recovered.Authorization}, &proof)
	testassert.False(t, err != nil || done.State != "done", "completion: %s %v", done.State, err)

	after, err := host.TaskIntegration(ctx, id)
	testassert.False(t, err != nil || !reflect.DeepEqual(after, original), "changed receipt after retry: %+v %v", after, err)
}

type groupIssueStubProvider struct {
	repo         issue.Repository
	sourceKey    string
	state        string
	stateVersion string
	actorID      int64
	comments     []issue.ResultComment
	posts        int
	closes       int
}

func (p *groupIssueStubProvider) ResolveRepository(context.Context, string, string) (issue.Repository, error) {
	return p.repo, nil
}

func (p *groupIssueStubProvider) ListIssues(context.Context, issue.Repository, issue.IssueQuery) (issue.IssuePage, error) {
	return issue.IssuePage{}, errors.New("unexpected list")
}

func (p *groupIssueStubProvider) GetIssue(context.Context, issue.Repository, int, bool) (issue.IssueSnapshot, error) {
	return issue.IssueSnapshot{}, errors.New("unexpected issue read")
}

func (p *groupIssueStubProvider) ReadResult(_ context.Context, _ issue.Repository, number int) (issue.ResultRemote, error) {
	return issue.ResultRemote{SourceKey: p.sourceKey, IssueID: int64(number), State: p.state, StateVersion: p.stateVersion, Revision: "first", ActorID: p.actorID, Comments: append([]issue.ResultComment(nil), p.comments...)}, nil
}

func (p *groupIssueStubProvider) PostResult(_ context.Context, _ issue.Repository, _ int, body string) (issue.ResultComment, error) {
	p.posts++
	c := issue.ResultComment{ID: int64(500 + p.posts), AuthorID: p.actorID, Body: body}
	p.comments = append(p.comments, c)
	return c, nil
}

func (p *groupIssueStubProvider) CloseResult(_ context.Context, _ issue.Repository, _ int) error {
	p.closes++
	p.state = "closed"
	p.stateVersion = "closed-v1"
	return nil
}

func TestIssueResultCoupledWithNormalGroupDelivery(t *testing.T) {
	t.Parallel()
	ctx := t.Context()
	repo := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	var imported issue.ImportResult
	var query api.IssueResultQuery

	w := testGroupProgress(t, false, false, func(w *coordWorld) {
		hostA := w.f.project("host-a")
		snap, err := issue.BuildImportSnapshot(issue.IssueSnapshot{Repository: repo, Number: 42, Title: "Deliver grouped work for issue", URL: "https://github.com/test/repo/issues/42", State: "open", CreatedAt: time.Now(), UpdatedAt: time.Now(), FetchedAt: time.Now()})
		testassert.NoErr(t, err)

		encoded, err := issue.MarshalImportSnapshot(snap)
		testassert.NoErr(t, err)

		rawImport, err := hostA.ImportIssue(ctx, "group-issue-import", api.IssueImport{Snapshot: encoded, Language: "en"})
		testassert.NoErr(t, err)
		testassert.NoErr(t, json.Unmarshal(rawImport, &imported))

		anchorCard, err := hostA.Show(ctx, imported.TaskID)
		testassert.NoErr(t, err)

		anchorText := strings.ReplaceAll(anchorCard.Text, "<FILL_IN>", "filled")
		anchorText = strings.Replace(anchorText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		anchorText = strings.Replace(anchorText, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		anchorText = strings.Replace(anchorText, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: verified\n", 1)
		anchorText = strings.Replace(anchorText, "## SUMMARY", "## SUMMARY\n\nGroup delivery resolved the issue. Verified: go test ./...\n", 1)
		testassert.NoErr(t, testassert.ErrOf(hostA.PutDocument(ctx, "anchor-prep", imported.TaskID, api.Document{Path: "spec.md", Text: anchorText, ExpectedRevision: anchorCard.Revision}, nil)))
		testassert.NoErr(t, testassert.ErrOf(hostA.Move(ctx, "anchor-todo", imported.TaskID, api.Move{State: "todo"}, nil)))

		anchorGrant, err := claim(t, hostA, imported.TaskID, "host-a")
		testassert.NoErr(t, err)

		prepareCompletableCard(t, hostA, anchorGrant)
		closeNoDeliveryPlan(t, hostA, anchorGrant, "")
		anchorProof := &client.Claim{Token: anchorGrant.Token, Generation: anchorGrant.Claim.Generation}
		testassert.NoErr(t, testassert.ErrOf(hostA.Move(ctx, "anchor-done", imported.TaskID, api.Move{State: "done", Result: "completed"}, anchorProof)))

		sourceLine := "SOURCE_ISSUE: " + imported.SourceKey + " (anchor: " + imported.TaskID + ")\n"
		for i, id := range w.tasks {
			card := w.show(id)
			holder := w.holder(i)
			updated := strings.Replace(card.Text, "## DISCUSSION\n", "## DISCUSSION\n\n"+sourceLine, 1)
			testassert.NoErr(t, testassert.ErrOf(w.hosts[i].PutDocument(ctx, "bind-group-"+id, id, api.Document{Path: "spec.md", Text: updated, ExpectedRevision: card.Revision}, &holder)))
		}

		query = api.IssueResultQuery{SourceKey: imported.SourceKey, TaskID: imported.TaskID}
		testassert.Err(t, testassert.ErrOf(hostA.IssueResult(ctx, query)), "service admitted group work set before group members completed wrap-up into done/")
	})
	hostA := w.f.project("host-a")

	cA, err := client.New(w.f.http.URL, "host-a")
	testassert.NoErr(t, err)

	home := filepath.Join(t.TempDir(), "client-home")
	testassert.NoErr(t, os.MkdirAll(home, 0700))

	info, err := cA.ProjectByName(ctx, "demo")
	testassert.NoErr(t, err)

	sess := &remote.Session{Client: cA, Project: hostA, Info: info, ServerURL: w.f.http.URL, Home: home}

	localRoot, err := sess.LocalDataRoot()
	testassert.NoErr(t, err)

	issueCtx := issue.WithRemoteResult(ctx, sess, t.TempDir())
	prov := &groupIssueStubProvider{repo: repo, sourceKey: imported.SourceKey, state: "open", stateVersion: "open-v1", actorID: 7}
	view, err := issue.InspectResult(issueCtx, prov, localRoot, repo, 42, imported.TaskID)
	testassert.NoErr(t, err)
	testassert.Eq(t, len(view.Cards), 3, "expected 3 admitted work-set cards (anchor + 2 group members), got %d", len(view.Cards))

	count := 0
	for _, card := range view.Cards {
		section, _ := board.SectionBody(card.Spec, "ACCEPTANCE_CRITERIA")
		for line := range strings.SplitSeq(section, "\n") {
			if strings.HasPrefix(line, "- [ ] ") || strings.HasPrefix(line, "- [x] ") {
				count++
			}
		}
	}
	outcomes := make([]string, count)
	for i := range outcomes {
		outcomes[i] = "met"
	}
	proposal := issue.ResultProposal{
		Token: view.Token, Outcomes: outcomes,
		Checks:             []issue.ResultCheck{{Command: "go test ./...", Status: "pass"}},
		Body:               "All grouped work is complete and verified.",
		FullyResolved:      true,
		ResolutionEvidence: "Group delivery resolved the issue.",
	}
	pub, err := issue.ApplyResult(issueCtx, prov, localRoot, repo, 42, imported.TaskID, proposal)
	testassert.False(t, err != nil || prov.posts != 1, "publish group issue result: %+v %v posts=%d", pub, err, prov.posts)

	view, err = issue.InspectResult(issueCtx, prov, localRoot, repo, 42, imported.TaskID)
	testassert.NoErr(t, err)

	if _, err := issue.DecideResult(issueCtx, prov, localRoot, repo, 42, imported.TaskID, issue.ResultDecision{Token: view.Token, Version: pub.Version, Decision: "yes", UserReference: "group-close-v1"}); err != nil || prov.closes != 1 {
		t.Fatalf("close group issue result: %v closes=%d", err, prov.closes)
	}

	for _, id := range append([]string{imported.TaskID}, w.tasks[:]...) {
		card, err := hostA.Show(ctx, id)
		testassert.False(t, err != nil || card.State != "done" || strings.TrimSpace(board.MetadataFrom(card.Text, board.FieldResult)) != "completed", "board read-back for %s: state=%s err=%v", id, card.State, err)
	}
	central, err := hostA.IssueResult(ctx, query)
	testassert.False(t, err != nil || central.Revision == 0, "central issue read-back: rev=%d err=%v", central.Revision, err)

	var store issue.ResultStore
	testassert.NoErr(t, json.Unmarshal(central.Store, &store))

	rec := store.Records[pub.Version]
	testassert.False(t, rec == nil || rec.Status != "published" || len(rec.Decisions) != 1 || rec.Decisions[0].Status != "closed", "central persisted group issue record: %+v", rec)
}

func TestNormalGroupDeliveryReachesDone(t *testing.T) {
	t.Parallel()
	testGroupProgress(t, false, false, nil)
}

func TestGroupProgressAfterWithdrawal(t *testing.T) {
	t.Parallel()
	testGroupProgress(t, true, false, nil)
}

func TestGroupProgressAfterReviewFix(t *testing.T) {
	t.Parallel()
	testGroupProgress(t, false, true, nil)
}

func testGroupProgress(t *testing.T, withdraw, rework bool, beforeWrapUp func(*coordWorld)) *coordWorld {
	t.Helper()
	ctx := t.Context()
	var extra api.Task
	w := newCoordWorld(t, func(s *worldSpec) {
		s.working = [2]bool{true, true}
		if withdraw {
			s.additionalMember = func(p *client.Project) string {
				extra = withTaskBranch(t, p, todoTask(t, p, "unplanned", coordGroup))
				return extra.TaskID
			}
		}
	})
	var extraProof client.Claim
	if withdraw {
		grant, err := claim(t, w.f.project("host-c"), extra.TaskID, "host-c")
		testassert.NoErr(t, err)

		extraProof = client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	}
	var members []groupDeliveryMember
	for i, id := range w.tasks {
		host, holder := w.hosts[i], w.holder(i)
		recordNoResiduals(t, host, id, holder)
		w.toReview(i)
		card := w.show(id)
		testassert.NotNil(t, card.Delivery, "%s has no published delivery", id)

		members = append(members, groupDeliveryMember{taskID: id, delivery: card.Delivery.Commit})
	}

	plan := w.plan("normal-plan", required(), coordBase, coordTarget)
	plan.Sealed = false
	testassert.NoErr(t, w.writePlan(plan, "normal-plan", w.proof()))

	if withdraw {
		withdrawWorkingMember(t, w, extra.TaskID, extraProof)
		members = append(members, groupDeliveryMember{taskID: extra.TaskID, done: true})
	}
	target := coordTarget
	request := func(target string) api.IntegrationRequest {
		input := groupDeliverInput(t, w.coordinator, coordGroup, w.request.ExecutionID, "normal-delivery", coordBase, target, members)
		input.Containment = api.IntegrationFastForward
		input.Edges = []api.IntegrationEdge{edge(coordBase, target)}
		for _, m := range members {
			if !m.done {
				input.Edges = append(input.Edges, edge(m.delivery, target))
			}
		}
		return input
	}
	_, err := w.coordinator.ClaimIntegration(ctx, "", request(target), *w.proof())
	requireMessageParts(t, err, api.CodeBoardRejected, []string{plan.Batches[0].BatchID, "open batches"}, nil)
	for _, id := range w.tasks {
		if card := w.show(id); card.State != "review" {
			t.Fatalf("premature group delivery moved %s to %s", id, card.State)
		}
		_, err := w.coordinator.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}

	batch := plan.Batches[0].BatchID
	clean := w.prepareRequest("normal-pmqa", batch, 0, required())
	if rework {
		clean = reviewFixAndResubmit(t, w, batch)
		target = clean.Input.Commit
		card := w.show(w.tasks[0])
		testassert.False(t, card.Delivery == nil || card.Delivery.Commit != target, "fix delivery: %+v", card.Delivery)

		members[0].delivery = card.Delivery.Commit
	}
	run := w.finalize(w.prepare(clean), cleanReviewReport)
	publishAssigned(t, w, run, map[string][]string{})
	w.closeBatch(batch, map[string]board.ReviewRoleConclusion{"PMQA": {RunID: run.RunID, PassedAt: target, Basis: "reviewed group target"}})
	seal := board.ReviewPlanExtension{PlanID: plan.PlanID, ExpectedRevision: readPlan(t, w.coordinator, plan.PlanID).Revision, Seal: true, Author: "coordinator", Basis: "review complete"}
	testassert.NoErr(t, testassert.ErrOf(w.coordinator.ReviewAction(ctx, "", "extend-plan", seal, w.proof())))

	if rework {
		_, err := w.coordinator.ClaimIntegration(ctx, "", request(coordTarget), *w.proof())
		requireMessageParts(t, err, api.CodeEvidenceIncomplete, []string{"closed review target", target, coordTarget}, nil)
	}
	input := request(target)
	if withdraw {
		forged := request(target)
		forged.Members[len(members)-1].DeliveryCommit = target
		_, err := w.coordinator.ClaimIntegration(ctx, "", forged, *w.proof())
		requireMessageParts(t, err, api.CodeEvidenceIncomplete, []string{"excluded member cannot contribute"}, nil)
	}
	final := integrate(t, w.coordinator, input, "normal", *w.proof())
	var confirmed []string
	for _, m := range final.Request.Members {
		confirmed = append(confirmed, m.TaskID)
	}
	testassert.True(t, slices.Equal(slices.Sorted(slices.Values(confirmed)), slices.Sorted(slices.Values(w.request.Request.Members))), "confirmed roster: %v", confirmed)

	if beforeWrapUp != nil {
		beforeWrapUp(w)
	}
	finishGroupMembers(t, w, final)
	if withdraw {
		card := w.show(extra.TaskID)
		testassert.False(t, card.State != "archived" || !strings.Contains(card.Text, "- RESULT: cancelled"), "withdrawn card: %s", card.Text)

		_, err := w.coordinator.TaskIntegration(ctx, extra.TaskID)
		expectCode(t, err, api.CodeNotFound)
	}
	return w
}

func withdrawWorkingMember(t *testing.T, w *coordWorld, id string, holder client.Claim) {
	t.Helper()
	ctx := t.Context()
	testassert.Eq(t, w.show(id).State, "working", "unplanned member never started")

	_, err := w.f.project("host-c").Move(ctx, "", id, api.Move{State: "archived", Result: "cancelled", Reason: "scope withdrawn", Decision: "fixture"}, &holder)
	testassert.NoErr(t, err)

	raw, err := w.coordinator.ReviewProgress(ctx, id)
	testassert.NoErr(t, err)

	var progress board.ReviewProgress
	testassert.NoErr(t, json.Unmarshal(raw, &progress))
	testassert.False(t, progress.Status != "excluded" || progress.PlanID != "" || progress.Exclusion == nil || progress.Exclusion.FromState != "working" || progress.Exclusion.State != "archived", "withdrawal evidence: %+v", progress)

	remaining, err := w.coordinator.ReviewRemaining(ctx, w.request.Request.Members)
	testassert.False(t, err != nil || !slices.Equal(slices.Sorted(slices.Values(remaining)), slices.Sorted(slices.Values(w.tasks[:]))), "remaining %v: %v", remaining, err)
}

func finishGroupMembers(t *testing.T, w *coordWorld, final api.Integration) {
	t.Helper()
	ctx := t.Context()
	byID := make(map[string]api.IntegrationMember, len(final.Request.Members))
	for _, member := range final.Request.Members {
		byID[member.TaskID] = member
	}
	var firstDone api.Task
	for i, id := range w.tasks {
		member := byID[id]
		host, holder := w.hosts[i], w.holder(i)
		receipt, err := host.TaskIntegration(ctx, id)
		testassert.False(t, err != nil || receipt.Request.ExecutionID != final.Request.ExecutionID || receipt.ObservedTarget != final.Request.Commit, "receipt for %s: %+v, %v", id, receipt, err)

		wrap := wrapUpRound(t, host, member, receipt, "wrap-"+id)
		prepared, err := host.DispatchAction(ctx, "", id, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: w.show(id).Revision}, holder)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(host.Move(ctx, "", id, api.Move{State: "working", Authorization: prepared.Authorization}, &holder)))

		done, err := host.Move(ctx, "", id, api.Move{State: "done", Result: "completed", DeliveryCommit: receipt.Request.Commit, Authorization: prepared.Authorization}, &holder)
		testassert.False(t, err != nil || done.MoveReceipt == nil || done.MoveReceipt.Dispatch == nil || done.MoveReceipt.Dispatch.State != board.DispatchCompleted, "wrap-up for %s: %+v, %v", id, done.MoveReceipt, err)

		if i == 0 {
			firstDone = w.show(id)
			testassert.False(t, firstDone.State != "done" || w.show(w.tasks[1]).State != "review", "expected one completed and one pending wrap-up")
		}
	}
	if first := w.show(w.tasks[0]); first.Revision != firstDone.Revision || first.Text != firstDone.Text || first.State != "done" {
		t.Fatalf("second wrap-up changed the first card: %v", first)
	}
	for _, id := range w.tasks {
		if card := w.show(id); card.State != "done" {
			t.Fatalf("final state of %s: %s", id, card.State)
		}
	}
}

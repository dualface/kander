package server_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"fmt"
	"net/http"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/testassert"
)

func seedRosterWithdrawals(t *testing.T, f *fixture, group string, n int) []groupDeliveryMember {
	t.Helper()
	if n <= 0 {
		return nil
	}
	p := f.project("roster-seed")
	first := backlogTask(t, p, "withdraw-000", group)
	archived, err := p.Move(t.Context(), "", first.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "withdrawn from delivery", Decision: "withdraw-scope"}, nil)
	testassert.NoErr(t, err)
	members := make([]groupDeliveryMember, 0, n)
	members = append(members, groupDeliveryMember{taskID: first.TaskID, done: true})
	if n == 1 {
		return members
	}
	prefix := strings.TrimSuffix(first.TaskID, "withdraw-000-task")
	specs := make(map[string]string, n-1)
	for i := 1; i < n; i++ {
		slug := fmt.Sprintf("withdraw-%03d", i)
		id := prefix + slug + "-task"
		specs[id] = strings.ReplaceAll(archived.Text, "withdraw-000", slug)
		members = append(members, groupDeliveryMember{taskID: id, done: true})
	}
	f.srv.SeedArchivedGroupSpecs(t, "demo", first.TaskID, specs)
	return members
}

func TestGroupDeliveryRosterBoundaries(t *testing.T) {
	t.Parallel()
	for _, size := range []int{255, 256, 257} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
			t.Parallel()
			f := newFixture(t)
			p, ctx := f.project("host-a"), t.Context()
			const group = "20261209-roster-group"
			peer := startGroupMember(t, f, p, "host-a", "contributor", group, coordTarget, false)
			members := seedRosterWithdrawals(t, f, group, size-1)
			members = append(members, peer)
			ids := make([]string, len(members))
			for i, m := range members {
				ids[i] = m.taskID
			}
			cwd, holder := "project:"+p.ID(), peer.claim()
			contributors := []string{peer.taskID}
			plan := board.ReviewPlan{Schema: 1, PlanID: "remaining-plan", Sealed: true, Author: "codex", Basis: "review remaining contributor", CWD: cwd, ReportLanguage: "en", TaskIDs: contributors,
				Batches: []board.ReviewPlanBatch{{BatchID: "remaining-batch", TaskIDs: contributors, Base: coordBase, TargetCommit: coordTarget, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository"}}}}
			testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "", plan, &holder)))

			closeNABatchOverHTTP(t, p, "remaining-batch", cwd, coordTarget, &holder)
			req, lease := claimGroupCoordinator(t, p, group, ids)
			proof := client.Claim{Token: lease.Token, Generation: lease.Claim.Generation}
			in := groupDeliverInput(t, p, group, req.ExecutionID, "roster-delivery", coordBase, coordTarget, members)
			if size > api.RosterPartLimit {
				card, err := p.Show(ctx, peer.taskID)
				testassert.NoErr(t, err)
				testassert.NoErr(t, testassert.ErrOf(p.PutDocument(ctx, "", peer.taskID, api.Document{Path: "report.md", Text: "Current review evidence.", ExpectedRevision: card.Revision}, &holder)))

				_, err = p.ClaimIntegration(ctx, "stale-roster", in, proof)
				expectCode(t, err, api.CodeRevisionConflict)
				_, err = p.TaskIntegration(ctx, peer.taskID)
				expectCode(t, err, api.CodeNotFound)
				obs, err := p.IntegrationObservation(ctx, api.IntegrationID(in.TargetRef))
				testassert.False(t, err != nil || obs.Integration != nil, "stale upload reserved the target: %+v, %v", obs, err)

				in = groupDeliverInput(t, p, group, req.ExecutionID, "roster-delivery", coordBase, coordTarget, members)
			}
			g, err := p.ClaimIntegration(ctx, "deliver-full-roster", in, proof)
			testassert.NoErr(t, err)

			again, err := p.ClaimIntegration(ctx, "deliver-full-roster", in, proof)
			testassert.False(t, err != nil || !reflect.DeepEqual(g, again), "replayed grant differs, error %v", err)

			confirmGroupIntegration(t, f, p, g, coordBase, coordTarget)
			receipt, err := p.TaskIntegration(ctx, peer.taskID)
			testassert.False(t, err != nil || receipt.Phase != "integrated" || receipt.Request.ExecutionID != in.ExecutionID || receipt.ObservedTarget != coordTarget, "unexpected member receipt: phase=%s, error=%v", receipt.Phase, err)

			var confirmed []string
			var contributor api.IntegrationMember
			for _, m := range receipt.Request.Members {
				confirmed = append(confirmed, m.TaskID)
				if m.TaskID == peer.taskID {
					contributor = m
				} else {
					testassert.Eq(t, m.DeliveryCommit, "", "unexpected contribution from %s", m.TaskID)
				}
			}
			testassert.False(t, !slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(confirmed))) || contributor.DeliveryCommit != coordTarget, "receipt lost its frozen roster or its contribution")

			wrap := wrapUpRound(t, p, contributor, receipt, "wrap-roster")
			w, err := p.DispatchAction(ctx, "", peer.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: contributor.Revision}, holder)
			testassert.NoErr(t, err)
			testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", peer.taskID, api.Move{State: "working", Authorization: w.Authorization}, &holder)))
			testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", peer.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: w.Authorization}, &holder)))

			list, err := p.ListWithOptions(ctx, api.TaskListOptions{Group: group})
			testassert.False(t, err != nil || len(list.Tasks) != size, "final roster has %d entries: %v", len(list.Tasks), err)

			for _, m := range list.Tasks {
				if m.TaskID == peer.taskID {
					testassert.False(t, m.State != "done" || m.Result != "completed", "contributor ended in %s/%s", m.State, m.Result)
				} else {
					testassert.False(t, m.State != "archived" || m.Result != "cancelled", "%s ended in %s/%s", m.TaskID, m.State, m.Result)
				}
			}
			_, err = p.TaskIntegration(ctx, members[0].taskID)
			expectCode(t, err, api.CodeNotFound)
		})
	}
}

func TestIntegrationRosterResumesAfterRestart(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	ctx := t.Context()
	p := f.project("roster-coordinator")
	const group = "20261209-replay-roster-group"
	one := startGroupMember(t, f, f.project("host-a"), "host-a", "replay-a", group, coordTarget, false)
	two := startGroupMember(t, f, f.project("host-b"), "host-b", "replay-b", group, coordTarget, false)
	ids := []string{one.taskID, two.taskID}
	req, lease := claimGroupCoordinator(t, p, group, ids)
	w := &coordWorld{t: t, f: f, coordinator: p, tasks: ids, lease: lease, request: req}
	plan := w.plan("roster-replay-plan", notApplicable(), coordBase, coordTarget)
	testassert.NoErr(t, w.writePlan(plan, "", w.proof()))

	w.closeBatch(plan.Batches[0].BatchID, nil)
	input := groupDeliverInput(t, p, group, req.ExecutionID, "replay-delivery", coordBase, coordTarget, []groupDeliveryMember{one, two})
	digest, err := api.IntegrationRosterDigest(input)
	testassert.NoErr(t, err)

	base := "/api/v1/projects/" + p.ID() + "/integrations/" + api.IntegrationID(input.TargetRef) + "/rosters/" + digest
	head := input
	head.Members, head.Edges = nil, nil
	first := api.IntegrationRosterPart{GroupID: group, ActorExecutionID: input.ActorExecutionID, ExecutionID: input.ExecutionID, Count: 2, Members: input.Members[:1], Edges: input.Edges}
	last := first
	last.Index, last.Members, last.Edges = 1, input.Members[1:], nil
	type reply struct {
		status int
		code   string
		body   []byte
		err    error
	}
	post := func(route, actor, key string, body any) reply {
		b, err := json.Marshal(body)
		if err != nil {
			return reply{err: err}
		}
		r := httptest.NewRequestWithContext(ctx, http.MethodPost, base+route, bytes.NewReader(b))
		r.Header.Set(api.HeaderProtocol, "8")
		r.Header.Set(api.HeaderClientID, actor)
		r.Header.Set(api.HeaderClaimGen, fmt.Sprint(lease.Claim.Generation))
		r.Header.Set(api.HeaderClaimToken, lease.Token)
		r.Header.Set(api.HeaderIdempotencyKey, key)
		response := httptest.NewRecorder()
		f.srv.Handler().ServeHTTP(response, r)
		answer := reply{status: response.Code, body: response.Body.Bytes()}
		if response.Code >= 400 {
			var rejection api.Error
			if err := json.Unmarshal(answer.body, &rejection); err != nil {
				return reply{status: response.Code, body: answer.body, err: err}
			}
			answer.code = rejection.Code
		}
		return answer
	}
	const actor = "roster-coordinator"
	expect := func(got reply, code string) {
		t.Helper()
		testassert.Nil(t, got.err, "invalid HTTP fixture or response: %v, body %s", got.err, got.body)
		testassert.False(t, got.code != code || code == "" && got.status != http.StatusOK, "expected %q, got HTTP %d: %s", code, got.status, got.body)
	}
	expect(post("/claim", actor, "replay-grant", head), api.CodeRosterIncomplete)
	expect(post("/parts", actor, "out-of-order", last), api.CodeInvalidRequest)
	expect(post("/parts", actor, "first-page", first), "")
	expect(post("/claim", actor, "replay-grant", head), api.CodeRosterIncomplete)
	for _, id := range ids {
		_, err := p.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}
	dir, clock := f.dir, f.clock
	f.stop()
	f = start(t, dir, clock)
	p = f.project(actor)
	expect(post("/parts", actor, "first-page-retry", first), "")
	changed := first
	changed.Edges = nil
	expect(post("/parts", actor, "changed-page", changed), api.CodeIdempotencyMismatch)
	duplicate := last
	duplicate.Members = first.Members
	expect(post("/parts", actor, "cross-page-duplicate", duplicate), api.CodeInvalidRequest)
	other := last
	other.ExecutionID = "another-delivery"
	expect(post("/parts", actor, "other-execution", other), api.CodeIdempotencyMismatch)
	expect(post("/parts", actor, "last-page", last), "")
	expect(post("/claim", "different-client", "other-subject", head), api.CodeRosterIncomplete)
	wrong := head
	wrong.Commit = coordBase
	expect(post("/claim", actor, "other-material", wrong), api.CodeEvidenceIncomplete)
	for _, id := range ids {
		_, err := p.TaskIntegration(ctx, id)
		expectCode(t, err, api.CodeNotFound)
	}

	var groupCalls sync.WaitGroup
	answers := make([]reply, 2)
	for i := range answers {
		groupCalls.Go(func() { answers[i] = post("/claim", actor, "replay-grant", head) })
	}
	groupCalls.Wait()
	for _, r := range answers {
		testassert.Nil(t, r.err, r.err)
		testassert.False(t, r.status < 200 || r.status >= 300, "concurrent grant: %d %s", r.status, r.body)
	}
	var a, b api.IntegrationGrant
	testassert.False(t, json.Unmarshal(answers[0].body, &a) != nil || json.Unmarshal(answers[1].body, &b) != nil || a.Token == "" || !reflect.DeepEqual(a, b) || !reflect.DeepEqual(a.Integration.Request.Members, input.Members), "concurrent grant did not return one complete authorized execution")

	cmd := groupConfirmCommand(t, f, p, a, coordBase, coordTarget)
	proof := client.Claim{Token: a.Token, Generation: a.Integration.Generation}
	var receipts [2]api.Integration
	var failures [2]error
	for i := range receipts {
		groupCalls.Go(func() {
			receipts[i], failures[i] = p.IntegrationAction(ctx, fmt.Sprintf("confirmation-%d", i), a.Integration.ID, cmd, proof)
		})
	}
	groupCalls.Wait()
	testassert.False(t, failures[0] != nil || failures[1] != nil || receipts[0].Phase != "integrated" || !reflect.DeepEqual(receipts[0], receipts[1]), "concurrent confirmation returned different outcomes: %v", failures)

	f.stop()
	f.clock.advance(31 * time.Second)
	f = start(t, dir, clock)
	p = f.project(actor)
	equivalent := cmd
	equivalent.ObservedAt = cmd.ObservedAt.Add(time.Millisecond)
	equivalent.Edges = append([]api.IntegrationEdge{}, cmd.Edges...)
	equivalent.Edges = append(equivalent.Edges, cmd.Edges...)
	original, err := p.IntegrationAction(ctx, "confirm-after-restart", a.Integration.ID, equivalent, proof)
	if err != nil || !reflect.DeepEqual(original, receipts[0]) {
		t.Fatal("equivalent confirmation lost the original after restart and ticket expiry", err)
	}
	wrongTicket := cmd
	wrongTicket.ObservationTicket = "wrong"
	testassert.Err(t, testassert.ErrOf(p.IntegrationAction(ctx, "wrong-ticket", a.Integration.ID, wrongTicket, proof)), "replayed a confirmation without a signed observation of that revision")

	changedCmd := cmd
	changedCmd.ObservedTarget = coordBase
	testassert.Err(t, testassert.ErrOf(p.IntegrationAction(ctx, "changed-target", a.Integration.ID, changedCmd, proof)), "replayed a confirmation of different material")

	badProof := proof
	badProof.Token = "wrong-token"
	testassert.Err(t, testassert.ErrOf(p.IntegrationAction(ctx, "wrong-authority", a.Integration.ID, cmd, badProof)), "replayed a confirmation for the wrong authority")

	for _, id := range ids {
		got, err := p.TaskIntegration(ctx, id)
		testassert.False(t, err != nil || got.Phase != "integrated" || got.Request.ExecutionID != input.ExecutionID || len(got.Request.Members) != 2, "confirmed receipt for %s: %s, %v", id, got.Phase, err)
	}
}

func TestIntegrationRefusalNamesTheMemberWhoseReviewIsNotClosed(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	commit := strings.Repeat("b", 40)
	member, grant := integrationTaskPlan(t, f, p, "host-a", "integrate-unsealed", commit, commit, false)
	input := integrationInput(t, p, member, grant.Claim.ExecutionID, "unsealed-review")
	_, err := p.ClaimIntegration(t.Context(), "unsealed-review-target", input, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})
	var refusal *api.Error
	testassert.False(t, !errors.As(err, &refusal) || refusal.BoardCode == "", "an unsealed plan was not refused by the review gate: %v", err)
	testassert.False(t, !strings.HasPrefix(refusal.Message, "member "+member.TaskID+": ") || !strings.Contains(refusal.Message, "unclosed review batches: unsealed-plan"), "refusal %q does not name the member before the board reason", refusal.Message)
	testassert.False(t, refusal.Code != api.CodeBoardRejected || refusal.BoardCode != "board.review_evidence_invalid", "the prefix changed the code: %s / %s", refusal.Code, refusal.BoardCode)
}

func TestIntegrationRefusalStatesTheClosedTargetAndTheRequestedCommit(t *testing.T) {
	t.Parallel()
	f := newFixture(t)
	p := f.project("host-a")
	delivery, closed := strings.Repeat("c", 40), strings.Repeat("d", 40)
	member, grant := integrationTaskAt(t, f, p, "host-a", "integrate-mismatch", delivery, closed)
	input := integrationInput(t, p, member, grant.Claim.ExecutionID, "mismatched-target")
	_, err := p.ClaimIntegration(t.Context(), "mismatched-closed-target", input, client.Claim{Token: grant.Token, Generation: grant.Claim.Generation})
	expectCode(t, err, api.CodeEvidenceIncomplete)
	want := "integration requires the closed review target " + closed + " of member " + member.TaskID + "; the request names " + delivery
	testassert.False(t, !strings.Contains(err.Error(), want) || strings.Contains(err.Error(), "review status"), "refusal %q, want %q", err, want)
}

func TestGroupDeliveryAfterUnplannedExclusion(t *testing.T) {
	t.Parallel()
	for _, from := range []string{"backlog", "todo", "working", "review"} {
		for _, to := range []string{"archived", "trash"} {
			t.Run(from+"-"+to, func(t *testing.T) {
				f := newFixture(t)
				p, ctx := f.project("host-a"), t.Context()
				const group = "20261208-unplanned-group"
				base, head := strings.Repeat("a", 40), strings.Repeat("b", 40)
				peer := startGroupMember(t, f, p, "host-a", "peer", group, head, false)
				withdrawn := backlogTask(t, p, "unplanned", group)
				id := withdrawn.TaskID
				var holder *client.Claim
				if from != "backlog" {
					var err error
					if withdrawn, err = p.Move(ctx, "", id, api.Move{State: "todo"}, nil); err != nil {
						t.Fatal(err)
					}
				}
				if from == "working" || from == "review" {
					withTaskBranch(t, p, withdrawn)
					grant, err := claim(t, p, id, "host-a")
					testassert.NoErr(t, err)

					holder = &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
					if from == "review" {
						recordNoResiduals(t, p, id, *holder)
						stageDelivery(t, p, grant, head)
						testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", id, api.Move{State: "review", DeliveryCommit: head}, holder)))
					}
				}
				result := "cancelled"
				if to == "trash" {
					result = "trashed"
				}
				testassert.NoErr(t, testassert.ErrOf(p.Move(ctx, "", id, api.Move{State: to, Result: result, Reason: "scope withdrawn", Decision: "fixture"}, holder)))

				raw, err := p.ReviewProgress(ctx, id)
				testassert.NoErr(t, err)

				var progress board.ReviewProgress
				testassert.NoErr(t, json.Unmarshal(raw, &progress))
				testassert.CheckFalse(t, progress.Status != "excluded" || progress.Exclusion == nil || progress.Exclusion.FromState != from || progress.Exclusion.State != to || progress.PlanID != "", "unplanned exclusion from %s to %s: %+v", from, to, progress)

				remaining, err := p.ReviewRemaining(ctx, []string{peer.taskID, id})
				testassert.False(t, err != nil || !slices.Equal(remaining, []string{peer.taskID}), "remaining=%v err=%v", remaining, err)

				cwd := "project:" + p.ID()
				members := []string{peer.taskID}
				plan := board.ReviewPlan{Schema: 1, PlanID: "peer-plan", Sealed: true, Author: "codex", Basis: "complete remaining work", CWD: cwd, ReportLanguage: "en", TaskIDs: members,
					Batches: []board.ReviewPlanBatch{{BatchID: "peer-batch", TaskIDs: members, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository"}}}}
				proof := peer.claim()
				testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "", plan, &proof)))

				closeNABatchOverHTTP(t, p, "peer-batch", cwd, head, &proof)
				req, lease := claimGroupCoordinator(t, p, group, []string{peer.taskID, id})
				input := groupDeliverInput(t, p, group, req.ExecutionID, "deliver-peer", base, head, []groupDeliveryMember{peer, {taskID: id, done: true}})
				coordProof := client.Claim{Token: lease.Token, Generation: lease.Claim.Generation}
				input.Members[1].DeliveryCommit = head
				expectCode(t, testassert.ErrOf(p.ClaimIntegration(ctx, "", input, coordProof)), api.CodeEvidenceIncomplete)

				input.Members[1].DeliveryCommit = ""
				grant, err := p.ClaimIntegration(ctx, "", input, coordProof)
				testassert.NoErr(t, err)

				confirmGroupIntegration(t, f, p, grant, base, head)
				receipt, err := p.TaskIntegration(ctx, peer.taskID)
				testassert.False(t, err != nil || receipt.Phase != "integrated" || receipt.Request.Commit != head, "remaining member receipt: %+v %v", receipt, err)

				expectCode(t, testassert.ErrOf(p.TaskIntegration(ctx, id)), api.CodeNotFound)
			})
		}
	}
}

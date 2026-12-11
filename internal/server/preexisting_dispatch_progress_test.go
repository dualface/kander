package server_test

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func patchDispatchFiles(t *testing.T, f *fixture, projectID, taskID, column, dispatchID string, includeIntent bool, mutate func(*board.Dispatch)) {
	t.Helper()
	root, err := f.srv.BoardRoot(projectID)
	if err != nil {
		t.Fatal(err)
	}
	names := []string{"state.json"}
	if includeIntent {
		names = append(names, "intent.json")
	}
	for _, name := range names {
		path := filepath.Join(root, column, taskID, "dispatches", dispatchID, name)
		raw, err := os.ReadFile(path)
		if err != nil {
			t.Fatalf("read dispatch file %s: %v", path, err)
		}
		var d board.Dispatch
		if err := json.Unmarshal(raw, &d); err != nil {
			t.Fatal(err)
		}
		mutate(&d)
		out, err := json.MarshalIndent(d, "", "  ")
		if err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, out, 0o600); err != nil {
			t.Fatal(err)
		}
	}
}

func requireUnboundAndReusable(t *testing.T, p *client.Project, taskID string, proof client.Claim) {
	t.Helper()
	card, err := p.Show(t.Context(), taskID)
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(card.Text, "DISPATCH_ID: ") {
		lines := strings.Split(card.Text, "\n")
		for _, line := range lines {
			if strings.HasPrefix(line, "- DISPATCH_ID:") && strings.TrimSpace(strings.TrimPrefix(line, "- DISPATCH_ID:")) != "" {
				t.Fatalf("expected card %s to be unbound, found %q", taskID, line)
			}
		}
	}
	// Verify a fresh sync round can now be prepared after cleanup.
	fresh := board.DispatchInput{
		ID:      "post-cleanup-sync",
		TaskID:  taskID,
		Kind:    "sync",
		Message: "Follow-up sync after pre-existing cleanup",
		Base:    strings.Repeat("a", 40),
	}
	next, err := p.DispatchAction(t.Context(), "prepare-after-cleanup", taskID, "prepare", api.DispatchCommand{Input: &fresh, CardRevision: card.Revision}, proof)
	if err != nil || next.State != board.DispatchPrepared {
		t.Fatalf("expected fresh prepare after cleanup, got %+v %v", next, err)
	}
}

func TestPreExistingDispatchAllSixPhasesUnbindAndNegativeControls(t *testing.T) {
	t.Run("prepared_sync_refuses_second_prepare_then_ends_to_unbound", func(t *testing.T) {
		m := newReviewMember(t, "pre-prepared", "20261211-d1-prep")
		in := board.DispatchInput{ID: "pre-sync-1", TaskID: m.task, Kind: "sync", Message: "Pre-existing sync", Base: strings.Repeat("a", 40)}
		round, err := m.holder.DispatchAction(t.Context(), "prep-1", m.task, "prepare", api.DispatchCommand{Input: &in, CardRevision: m.card.Revision}, m.proof)
		if err != nil || round.State != board.DispatchPrepared {
			t.Fatalf("prepare: %+v %v", round, err)
		}

		// Negative control 1: open bound round refuses preparing a second round.
		cur, err := m.holder.Show(t.Context(), m.task)
		if err != nil {
			t.Fatal(err)
		}
		second := board.DispatchInput{ID: "pre-sync-2", TaskID: m.task, Kind: "sync", Message: "Competing round", Base: strings.Repeat("a", 40)}
		_, err = m.holder.DispatchAction(t.Context(), "prep-2", m.task, "prepare", api.DispatchCommand{Input: &second, CardRevision: cur.Revision}, m.proof)
		expectCode(t, err, api.CodeBoardRejected)

		// Unbind via end without needing a decision (pending phase).
		ended, err := m.holder.DispatchAction(t.Context(), "end-prep", m.task, "end", api.DispatchCommand{
			DispatchID: round.Input.ID, Revision: round.Revision, State: board.DispatchFailed, Reason: "cleanup pre-existing prepared round",
		}, m.proof)
		if err != nil || ended.State != board.DispatchFailed {
			t.Fatalf("end prepared: %+v %v", ended, err)
		}
		requireUnboundAndReusable(t, m.holder, m.task, m.proof)
	})

	t.Run("unknown_expired_refuses_accept_allows_end", func(t *testing.T) {
		m := newReviewMember(t, "pre-unknown", "20261211-d1-unk")
		in := board.DispatchInput{ID: "pre-unk-1", TaskID: m.task, Kind: "sync", Message: "Pre-existing unknown sync", Base: strings.Repeat("a", 40)}
		round, err := m.holder.DispatchAction(t.Context(), "prep-unk", m.task, "prepare", api.DispatchCommand{Input: &in, CardRevision: m.card.Revision}, m.proof)
		if err != nil {
			t.Fatal(err)
		}
		cur, err := m.holder.Show(t.Context(), m.task)
		if err != nil {
			t.Fatal(err)
		}
		round, err = m.holder.DispatchAction(t.Context(), "att-unk", m.task, "attempt", api.DispatchCommand{DispatchID: round.Input.ID, Revision: round.Revision, CardRevision: cur.Revision}, m.proof)
		if err != nil || round.State != board.DispatchUnknown {
			t.Fatalf("attempt: %+v %v", round, err)
		}
		// Expire the round's ConfirmBy deadline while keeping CreatedAt < ConfirmBy < now.
		now := time.Now().UTC()
		patchDispatchFiles(t, m.f, m.holder.ID(), m.task, "review", round.Input.ID, true, func(d *board.Dispatch) {
			d.Input.CreatedAt = now.Add(-2 * time.Minute)
			d.Input.ConfirmBy = now.Add(-time.Minute)
		})

		// Negative control 4: expired pending round refuses accept.
		_, err = m.holder.Move(t.Context(), "accept-expired", m.task, api.Move{State: "working", Authorization: round.Authorization}, &m.proof)
		expectCode(t, err, api.CodeBoardRejected)

		// Ending the expired pending round without a decision succeeds and unbinds.
		ended, err := m.holder.DispatchAction(t.Context(), "end-expired", m.task, "end", api.DispatchCommand{
			DispatchID: round.Input.ID, Revision: round.Revision, State: board.DispatchFailed, Reason: "expired pending round",
		}, m.proof)
		if err != nil || ended.State != board.DispatchFailed {
			t.Fatalf("end expired unknown: %+v %v", ended, err)
		}
		requireUnboundAndReusable(t, m.holder, m.task, m.proof)
	})

	t.Run("accepted_requires_decision_for_end_or_completes_and_settles", func(t *testing.T) {
		// Path B: accepted end requires explicit decision.
		m := newReviewMember(t, "pre-acc-end", "20261211-d1-acc")
		in := board.DispatchInput{ID: "pre-acc-1", TaskID: m.task, Kind: "sync", Message: "Accepted round", Base: strings.Repeat("a", 40)}
		round, err := m.holder.DispatchAction(t.Context(), "prep-acc", m.task, "prepare", api.DispatchCommand{Input: &in, CardRevision: m.card.Revision}, m.proof)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := m.holder.Move(t.Context(), "acc-move", m.task, api.Move{State: "working", Authorization: round.Authorization}, &m.proof); err != nil {
			t.Fatal(err)
		}
		accepted, err := m.holder.Dispatch(t.Context(), m.task, in.ID)
		if err != nil || accepted.State != board.DispatchAccepted {
			t.Fatalf("accepted: %+v %v", accepted, err)
		}

		// Negative control 2: accepted end without decision is refused.
		_, err = m.holder.DispatchAction(t.Context(), "end-no-dec", m.task, "end", api.DispatchCommand{
			DispatchID: in.ID, Revision: accepted.Revision, State: board.DispatchFailed, Reason: "missing decision",
		}, m.proof)
		expectCode(t, err, api.CodeBoardRejected)

		// With decision, end releases the binding cleanly.
		ended, err := m.holder.DispatchAction(t.Context(), "end-with-dec", m.task, "end", api.DispatchCommand{
			DispatchID: in.ID, Revision: accepted.Revision, State: board.DispatchFailed, Reason: "authorized reset", Decision: "user-decision-acc",
		}, m.proof)
		if err != nil || ended.State != board.DispatchFailed {
			t.Fatalf("decided end: %+v %v", ended, err)
		}
		requireUnboundAndReusable(t, m.holder, m.task, m.proof)

		// Path A + Negative control 3: completed round refuses end and unbinds via settle.
		m2 := newReviewMember(t, "pre-cmp-settle", "20261211-d1-cmp")
		in2 := board.DispatchInput{ID: "pre-cmp-1", TaskID: m2.task, Kind: "sync", Message: "Complete then settle", Base: strings.Repeat("a", 40)}
		r2, err := m2.holder.DispatchAction(t.Context(), "prep-cmp", m2.task, "prepare", api.DispatchCommand{Input: &in2, CardRevision: m2.card.Revision}, m2.proof)
		if err != nil {
			t.Fatal(err)
		}
		working, err := m2.holder.Move(t.Context(), "acc-cmp", m2.task, api.Move{State: "working", Authorization: r2.Authorization}, &m2.proof)
		if err != nil {
			t.Fatal(err)
		}
		commit2 := strings.Repeat("c", 40)
		if _, err := m2.holder.PublishDelivery(t.Context(), "del-cmp", api.DeliveryEvidence{
			Purpose: "delivery", TaskID: m2.task, ExecutionID: m2.grant.Claim.ExecutionID, Generation: m2.grant.Claim.Generation,
			CardRevision: working.Revision, Commit: commit2, Ref: api.DeliveryRef(m2.holder.ID(), m2.task, m2.grant.Claim.Generation, commit2),
			Remote: "git@example.invalid:demo.git", ObservedAt: m2.f.clock.now(),
		}, m2.proof); err != nil {
			t.Fatal(err)
		}
		if _, err := m2.holder.Move(t.Context(), "complete-cmp", m2.task, api.Move{State: "review", DeliveryCommit: commit2, Authorization: r2.Authorization}, &m2.proof); err != nil {
			t.Fatal(err)
		}
		completed, err := m2.holder.Dispatch(t.Context(), m2.task, in2.ID)
		if err != nil || completed.State != board.DispatchCompleted {
			t.Fatalf("completed: %+v %v", completed, err)
		}

		// Negative control 3: completed round refuses end even with decision.
		_, err = m2.holder.DispatchAction(t.Context(), "end-completed", m2.task, "end", api.DispatchCommand{
			DispatchID: in2.ID, Revision: completed.Revision, State: board.DispatchFailed, Reason: "cannot end completed", Decision: "user-decision-cmp",
		}, m2.proof)
		expectCode(t, err, api.CodeBoardRejected)

		// Settle unbinds cleanly.
		settled, err := m2.holder.DispatchAction(t.Context(), "settle-cmp", m2.task, "settle", api.DispatchCommand{
			DispatchID: in2.ID, Revision: completed.Revision,
		}, m2.proof)
		if err != nil || settled.Settlement == nil {
			t.Fatalf("settle: %+v %v", settled, err)
		}
		requireUnboundAndReusable(t, m2.holder, m2.task, m2.proof)
	})

	t.Run("wrapup_with_grant_refuses_complete_to_review_and_unbinds_via_end", func(t *testing.T) {
		f := newFixture(t)
		p := f.project("host-a")
		commit := strings.Repeat("b", 40)
		member, grant := integrationTaskPlan(t, f, p, "host-a", "pre-wrapup", commit, commit, true,
			api.StartInput{Session: "claude pre-wrapup", Window: "tmux:$1:@1:%1"})
		proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
		integ := integrate(t, p, integrationInput(t, p, member, grant.Claim.ExecutionID, "pre-wrap-integ"), "pre-wrap", proof)
		input := wrapUpRound(t, p, member, integ, "pre-wrap-1")
		round, err := p.DispatchAction(t.Context(), "prep-wrap", member.TaskID, "prepare", api.DispatchCommand{Input: &input, CardRevision: member.Revision}, proof)
		if err != nil {
			t.Fatal(err)
		}
		card, err := p.Show(t.Context(), member.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		exit := board.WrapUpExitEvidence{
			Outcome: "stopped", CardRevision: card.Revision, ObservedAt: time.Now().UTC(),
			Session: board.MetadataFrom(card.Text, board.FieldSession), Window: board.MetadataFrom(card.Text, board.FieldWindow),
			Owner: board.MetadataFrom(card.Text, board.FieldOwner), StartedAt: board.MetadataFrom(card.Text, board.FieldStartedAt),
		}
		granted, err := p.DispatchAction(t.Context(), "auth-wrap", member.TaskID, "authorize-wrap-up", api.DispatchCommand{
			DispatchID: input.ID, Revision: round.Revision, Exit: &exit, Author: "coordinator", Reason: "executor stopped",
		}, proof)
		if err != nil || granted.WrapUpAuthority == nil {
			t.Fatalf("authorize-wrap-up: %+v %v", granted, err)
		}
		// Accept the wrap-up round into working.
		working, err := p.Move(t.Context(), "acc-wrap", member.TaskID, api.Move{State: "working", Authorization: granted.Authorization}, &proof)
		if err != nil {
			t.Fatal(err)
		}
		accepted, err := p.Dispatch(t.Context(), member.TaskID, input.ID)
		if err != nil || accepted.State != board.DispatchAccepted {
			t.Fatalf("accepted wrap-up: %+v %v", accepted, err)
		}

		// Negative control 5: wrap-up round refuses completing into review.
		commit3 := strings.Repeat("d", 40)
		if _, err := p.PublishDelivery(t.Context(), "del-wrap", api.DeliveryEvidence{
			Purpose: "delivery", TaskID: member.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation,
			CardRevision: working.Revision, Commit: commit3, Ref: api.DeliveryRef(p.ID(), member.TaskID, grant.Claim.Generation, commit3),
			Remote: "git@example.invalid:demo.git", ObservedAt: f.clock.now(),
		}, proof); err != nil {
			t.Fatal(err)
		}
		_, err = p.Move(t.Context(), "wrap-to-review", member.TaskID, api.Move{State: "review", DeliveryCommit: commit3, Authorization: granted.Authorization}, &proof)
		expectCode(t, err, api.CodeBoardRejected)

		// Decided end releases the wrap-up binding cleanly.
		ended, err := p.DispatchAction(t.Context(), "end-wrap", member.TaskID, "end", api.DispatchCommand{
			DispatchID: input.ID, Revision: accepted.Revision, State: board.DispatchCancelled, Reason: "reopen before wrap-up", Decision: "user-decision-wrap",
		}, proof)
		if err != nil || ended.State != board.DispatchCancelled {
			t.Fatalf("end wrap-up: %+v %v", ended, err)
		}
		requireUnboundAndReusable(t, p, member.TaskID, proof)
	})

	for _, legacyState := range []board.DispatchState{board.DispatchFailed, board.DispatchCancelled} {
		t.Run("legacy_bound_"+string(legacyState)+"_unbinds_via_decided_end", func(t *testing.T) {
			m := newReviewMember(t, "pre-leg-"+string(legacyState), "20261211-d1-leg")
			in := board.DispatchInput{ID: "pre-leg-" + string(legacyState), TaskID: m.task, Kind: "sync", Message: "Legacy bound round", Base: strings.Repeat("a", 40)}
			round, err := m.holder.DispatchAction(t.Context(), "prep-leg", m.task, "prepare", api.DispatchCommand{Input: &in, CardRevision: m.card.Revision}, m.proof)
			if err != nil {
				t.Fatal(err)
			}
			// Simulate legacy state where state.json reached failed/cancelled while card remained bound.
			patchDispatchFiles(t, m.f, m.holder.ID(), m.task, "review", in.ID, false, func(d *board.Dispatch) {
				d.State = legacyState
				d.Release = nil
			})
			// Decided end matching the legacy phase releases the binding while preserving the phase.
			ended, err := m.holder.DispatchAction(t.Context(), "end-leg", m.task, "end", api.DispatchCommand{
				DispatchID: in.ID, Revision: round.Revision, State: legacyState, Reason: "release legacy bound dispatch", Decision: "user-decision-legacy",
			}, m.proof)
			if err != nil || ended.State != legacyState || ended.Release == nil {
				t.Fatalf("legacy end: %+v %v", ended, err)
			}
			requireUnboundAndReusable(t, m.holder, m.task, m.proof)
		})
	}

	t.Run("cancel_exit_terminates_open_and_completed_bound_dispatches", func(t *testing.T) {
		m := newReviewMember(t, "pre-cancel-open", "20261211-d1-cancel")
		in := board.DispatchInput{ID: "pre-can-1", TaskID: m.task, Kind: "sync", Message: "Open round cancelled by user", Base: strings.Repeat("a", 40)}
		if _, err := m.holder.DispatchAction(t.Context(), "prep-can", m.task, "prepare", api.DispatchCommand{Input: &in, CardRevision: m.card.Revision}, m.proof); err != nil {
			t.Fatal(err)
		}
		archived, err := m.holder.Move(t.Context(), "archive-open", m.task, api.Move{
			State: "archived", Result: "cancelled", Reason: "scope dropped", Decision: "user-cancel-open",
		}, &m.proof)
		if err != nil || archived.State != "archived" {
			t.Fatalf("cancel open dispatch: %+v %v", archived, err)
		}
		disp, err := m.holder.Dispatch(t.Context(), m.task, in.ID)
		if err != nil || disp.State != board.DispatchCancelled {
			t.Fatalf("expected cancelled dispatch after archive, got %+v %v", disp, err)
		}
	})
}

func TestBlockingProposalsMultiAndInvalidIDUnblockAndStageCompleted(t *testing.T) {
	const group = "20261211-d1-proposals"

	t.Run("reject_all_including_invalid_id_unblocks_bare_move", func(t *testing.T) {
		m := newReviewMember(t, "prop-reject-all", group)
		bad := m.propose(t, api.RequestFix, "bad-prop", "bad-valid-initially")
		bad = m.seed(t, bad, func(r *api.CollabRequest) {
			r.Dispatch.ID = "../invalid-id"
		})
		good := m.propose(t, api.RequestSync, "good-prop", "good-sync-prop")
		m.answer(t, "accept-good", good.ID, api.RequestAccepted)

		// Bare move is refused while both proposals (invalid-ID open + accepted) block.
		_, err := m.bareMove("blocked-move")
		expectCode(t, err, api.CodeEvidenceIncomplete)

		// Reject only one: still blocked by the remaining proposal.
		m.answer(t, "reject-good", good.ID, api.RequestRejected)
		_, err = m.bareMove("still-blocked")
		expectCode(t, err, api.CodeEvidenceIncomplete)

		// Reject the invalid-ID proposal too: bare move now succeeds without changing cardRev beforehand.
		m.answer(t, "reject-bad", bad.ID, api.RequestRejected)
		moved, err := m.bareMove("unblocked-move")
		if err != nil || moved.State != "working" {
			t.Fatalf("expected bare move to succeed after rejecting all blocking proposals, got %+v %v", moved, err)
		}
	})

	t.Run("prepare_usable_proposal_invalidates_sibling_and_completes_to_done", func(t *testing.T) {
		c := &clock{}
		c.at.Store(time.Now().UTC().UnixNano())
		f := start(t, t.TempDir(), c)
		holder, sender := f.project("host-a"), f.project("host-b")
		commit := strings.Repeat("b", 40)
		member, grant := integrationTaskPlan(t, f, holder, "host-a", "prop-prepare-wrapup", commit, commit, true,
			api.StartInput{Session: "claude prop-wrap", Window: "tmux:$1:@1:%1"})
		proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
		integ := integrate(t, holder, integrationInput(t, holder, member, grant.Claim.ExecutionID, "prop-wrap-integ"), "prop-wrap-integ", proof)
		if _, err := holder.RecordResiduals(t.Context(), "res-prop", member.TaskID, api.ResidualRecord{None: true}, &proof); err != nil {
			t.Fatal(err)
		}
		revCard, err := holder.Show(t.Context(), member.TaskID)
		if err != nil {
			t.Fatal(err)
		}

		// Submit two open wrap-up proposals on the current card revision.
		wrap1 := wrapUpRound(t, holder, member, integ, "prop-wrap-1")
		first, err := sender.CreateRequest(t.Context(), "first-prop", revCard.TaskID, api.NewCollabRequest{
			Kind: api.RequestWrapUp, Message: wrap1.Message, Dispatch: &wrap1, CardRevision: revCard.Revision,
			TargetGeneration: grant.Claim.Generation, AcceptWithin: api.DurationOf(120 * time.Second),
		})
		if err != nil {
			t.Fatal(err)
		}
		wrap2 := wrapUpRound(t, holder, member, integ, "prop-wrap-2")
		second, err := sender.CreateRequest(t.Context(), "second-prop", revCard.TaskID, api.NewCollabRequest{
			Kind: api.RequestWrapUp, Message: wrap2.Message, Dispatch: &wrap2, CardRevision: revCard.Revision,
			TargetGeneration: grant.Claim.Generation, AcceptWithin: api.DurationOf(120 * time.Second),
		})
		if err != nil {
			t.Fatal(err)
		}
		// Preparing the usable proposal bumps card revision, invalidating the sibling proposal,
		// and accepting enters working under the dispatch fence.
		input := *first.Dispatch
		prepared, err := holder.DispatchAction(t.Context(), "prep-prop", revCard.TaskID, "prepare", api.DispatchCommand{
			Input: &input, CardRevision: revCard.Revision,
		}, proof)
		if err != nil || prepared.State != board.DispatchPrepared {
			t.Fatalf("prepare proposal: %+v %v", prepared, err)
		}
		listReq := func(id string) api.CollabRequest {
			t.Helper()
			listed, err := holder.Requests(t.Context(), revCard.TaskID)
			if err != nil {
				t.Fatal(err)
			}
			for _, r := range listed {
				if r.ID == id {
					return r
				}
			}
			t.Fatalf("request %s not found", id)
			return api.CollabRequest{}
		}
		if got := listReq(first.ID); got.Status != api.RequestAccepted {
			t.Fatalf("expected prepared proposal to be accepted, got %+v", got)
		}
		if got := listReq(second.ID); got.Status != api.RequestOpen || got.CardRevision != revCard.Revision {
			t.Fatalf("expected sibling proposal left behind on old revision, got %+v", got)
		}
		working, err := holder.Move(t.Context(), "accept-prop", revCard.TaskID, api.Move{State: "working", Authorization: prepared.Authorization}, &proof)
		if err != nil || working.State != "working" {
			t.Fatalf("accept prepared proposal: %+v %v", working, err)
		}

		// Completing the wrap-up dispatch into done settles the accepted proposal atomically to done (stageCompletedProposal).
		doneCard, err := holder.Move(t.Context(), "complete-prop", revCard.TaskID, api.Move{
			State: "done", Result: "completed", DeliveryCommit: member.DeliveryCommit, Authorization: prepared.Authorization,
		}, &proof)
		if err != nil || doneCard.State != "done" {
			t.Fatalf("complete wrap-up proposal: %+v %v", doneCard, err)
		}
		if got := listReq(first.ID); got.Status != api.RequestDone {
			t.Fatalf("expected proposal settled to done on dispatch completion, got %+v", got)
		}
	})
}

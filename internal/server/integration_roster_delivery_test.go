package server_test

import (
	"fmt"
	"net/http/httptest"
	"reflect"
	"slices"
	"strconv"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

// Seed withdrawals through the ordinary service routes. The integration calls
// use the differential handler, which also compares the index with the board.
func seedRosterWithdrawals(t *testing.T, f *fixture, group string, n int) []groupDeliveryMember {
	t.Helper()
	h := httptest.NewServer(f.srv.Handler())
	defer h.Close()
	c, err := client.New(h.URL, "roster-seed")
	if err != nil {
		t.Fatal(err)
	}
	project, err := c.Register(t.Context(), "demo", "git@example.invalid:demo.git")
	if err != nil {
		t.Fatal(err)
	}
	p := c.Project(project.ID)
	var members []groupDeliveryMember
	for i := range n {
		card := backlogTask(t, p, fmt.Sprintf("withdraw-%03d", i), group)
		_, err := p.Move(t.Context(), "", card.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "withdrawn from delivery", Decision: "withdraw-scope"}, nil)
		if err != nil {
			t.Fatal(err)
		}
		members = append(members, groupDeliveryMember{taskID: card.TaskID, done: true})
	}
	return members
}

func TestGroupDeliveryRosterBoundaries(t *testing.T) {
	for _, size := range []int{255, 256, 257} {
		t.Run(strconv.Itoa(size), func(t *testing.T) {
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
			if _, err := p.ReviewPlan(ctx, "", plan, &holder); err != nil {
				t.Fatal(err)
			}
			closeNABatchOverHTTP(t, p, "remaining-batch", cwd, coordTarget, &holder)
			req, lease := claimGroupCoordinator(t, p, group, ids)
			proof := client.Claim{Token: lease.Token, Generation: lease.Claim.Generation}
			in := groupDeliverInput(t, p, group, req.ExecutionID, "roster-delivery", coordBase, coordTarget, members)
			if size > api.RosterPartLimit {
				card, err := p.Show(ctx, peer.taskID)
				if err != nil {
					t.Fatal(err)
				}
				if _, err := p.PutDocument(ctx, "", peer.taskID, api.Document{Path: "report.md", Text: "Current review evidence.", ExpectedRevision: card.Revision}, &holder); err != nil {
					t.Fatal(err)
				}
				_, err = p.ClaimIntegration(ctx, "stale-roster", in, proof)
				expectCode(t, err, api.CodeRevisionConflict)
				_, err = p.TaskIntegration(ctx, peer.taskID)
				expectCode(t, err, api.CodeNotFound)
				obs, err := p.IntegrationObservation(ctx, api.IntegrationID(in.TargetRef))
				if err != nil || obs.Integration != nil {
					t.Fatalf("stale upload reserved the target: %+v, %v", obs, err)
				}
				in = groupDeliverInput(t, p, group, req.ExecutionID, "roster-delivery", coordBase, coordTarget, members)
			}
			g, err := p.ClaimIntegration(ctx, "deliver-full-roster", in, proof)
			if err != nil {
				t.Fatal(err)
			}
			again, err := p.ClaimIntegration(ctx, "deliver-full-roster", in, proof)
			if err != nil || !reflect.DeepEqual(g, again) {
				t.Fatalf("replayed grant differs, error %v", err)
			}
			confirmGroupIntegration(t, f, p, g, coordBase, coordTarget)
			receipt, err := p.TaskIntegration(ctx, peer.taskID)
			if err != nil || receipt.Phase != "integrated" || receipt.Request.ExecutionID != in.ExecutionID || receipt.ObservedTarget != coordTarget {
				t.Fatalf("unexpected member receipt: phase=%s, error=%v", receipt.Phase, err)
			}
			var confirmed []string
			var contributor api.IntegrationMember
			for _, m := range receipt.Request.Members {
				confirmed = append(confirmed, m.TaskID)
				if m.TaskID == peer.taskID {
					contributor = m
				} else if m.DeliveryCommit != "" {
					t.Fatalf("unexpected contribution from %s", m.TaskID)
				}
			}
			if !slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(confirmed))) || contributor.DeliveryCommit != coordTarget {
				t.Fatal("receipt lost its frozen roster or its contribution")
			}
			wrap := wrapUpRound(t, p, contributor, receipt, "wrap-roster")
			w, err := p.DispatchAction(ctx, "", peer.taskID, "prepare", api.DispatchCommand{Input: &wrap, CardRevision: contributor.Revision}, holder)
			if err != nil {
				t.Fatal(err)
			}
			if _, err = p.Move(ctx, "", peer.taskID, api.Move{State: "working", Authorization: w.Authorization}, &holder); err != nil {
				t.Fatal(err)
			}
			if _, err = p.Move(ctx, "", peer.taskID, api.Move{State: "done", Result: "completed", DeliveryCommit: coordTarget, Authorization: w.Authorization}, &holder); err != nil {
				t.Fatal(err)
			}
			list, err := p.ListWithOptions(ctx, api.TaskListOptions{Group: group})
			if err != nil || len(list.Tasks) != size {
				t.Fatalf("final roster has %d entries: %v", len(list.Tasks), err)
			}
			for _, m := range list.Tasks {
				if m.TaskID == peer.taskID {
					if m.State != "done" || m.Result != "completed" {
						t.Fatalf("contributor ended in %s/%s", m.State, m.Result)
					}
				} else if m.State != "archived" || m.Result != "cancelled" {
					t.Fatalf("%s ended in %s/%s", m.TaskID, m.State, m.Result)
				}
			}
			_, err = p.TaskIntegration(ctx, members[0].taskID)
			expectCode(t, err, api.CodeNotFound)
		})
	}
}

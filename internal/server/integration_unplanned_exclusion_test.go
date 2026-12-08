package server_test

import (
	"encoding/json"
	"slices"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
)

func TestGroupDeliveryAfterUnplannedExclusion(t *testing.T) {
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
					if err != nil {
						t.Fatal(err)
					}
					holder = &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
					if from == "review" {
						recordNoResiduals(t, p, id, *holder)
						stageDelivery(t, p, grant, head)
						if _, err := p.Move(ctx, "", id, api.Move{State: "review", DeliveryCommit: head}, holder); err != nil {
							t.Fatal(err)
						}
					}
				}
				result := "cancelled"
				if to == "trash" {
					result = "trashed"
				}
				if _, err := p.Move(ctx, "", id, api.Move{State: to, Result: result, Reason: "scope withdrawn", Decision: "fixture"}, holder); err != nil {
					t.Fatal(err)
				}
				raw, err := p.ReviewProgress(ctx, id)
				if err != nil {
					t.Fatal(err)
				}
				var progress board.ReviewProgress
				if err := json.Unmarshal(raw, &progress); err != nil {
					t.Fatal(err)
				}
				if progress.Status != "excluded" || progress.Exclusion == nil || progress.Exclusion.FromState != from || progress.Exclusion.State != to || progress.PlanID != "" {
					t.Errorf("unplanned exclusion from %s to %s: %+v", from, to, progress)
				}
				remaining, err := p.ReviewRemaining(ctx, []string{peer.taskID, id})
				if err != nil || !slices.Equal(remaining, []string{peer.taskID}) {
					t.Fatalf("remaining=%v err=%v", remaining, err)
				}
				cwd := "project:" + p.ID()
				members := []string{peer.taskID}
				plan := board.ReviewPlan{Schema: 1, PlanID: "peer-plan", Sealed: true, Author: "codex", Basis: "complete remaining work", CWD: cwd, ReportLanguage: "en", TaskIDs: members,
					Batches: []board.ReviewPlanBatch{{BatchID: "peer-batch", TaskIDs: members, Base: base, TargetCommit: head, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository"}}}}
				proof := peer.claim()
				if _, err := p.ReviewPlan(ctx, "", plan, &proof); err != nil {
					t.Fatal(err)
				}
				closeNABatchOverHTTP(t, p, "peer-batch", cwd, head, &proof)
				req, lease := claimGroupCoordinator(t, p, group, []string{peer.taskID, id})
				input := groupDeliverInput(t, p, group, req.ExecutionID, "deliver-peer", base, head, []groupDeliveryMember{peer, {taskID: id, done: true}})
				coordProof := client.Claim{Token: lease.Token, Generation: lease.Claim.Generation}
				input.Members[1].DeliveryCommit = head
				if _, err := p.ClaimIntegration(ctx, "", input, coordProof); !api.IsCode(err, api.CodeEvidenceIncomplete) {
					t.Fatalf("excluded member named as a contributor: %v", err)
				}
				input.Members[1].DeliveryCommit = ""
				grant, err := p.ClaimIntegration(ctx, "", input, coordProof)
				if err != nil {
					t.Fatal(err)
				}
				confirmGroupIntegration(t, f, p, grant, base, head)
				receipt, err := p.TaskIntegration(ctx, peer.taskID)
				if err != nil || receipt.Phase != "integrated" || receipt.Request.Commit != head {
					t.Fatalf("remaining member receipt: %+v %v", receipt, err)
				}
				if _, err := p.TaskIntegration(ctx, id); !api.IsCode(err, api.CodeNotFound) {
					t.Fatalf("excluded member acquired a receipt: %v", err)
				}
			})
		}
	}
}

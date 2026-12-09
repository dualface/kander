package remote_test

import (
	"context"
	"errors"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
)

// A group with one reviewed commit still freezes the entire roster. Run the
// normal coordinator command path against both supported Git transports.
func TestPagedGroupDeliveryThroughGitTransports(t *testing.T) {
	for _, transport := range []string{"origin", "local"} {
		t.Run(transport, func(t *testing.T) {
			var f *integrationFixture
			var restrictListing atomic.Bool
			var denials atomic.Int32
			if transport == "local" {
				f = newLocalIntegrationFixture(t, true)
			} else {
				f = newIntegrationGitFixtureWithHooks(t, server.Hooks{Authorize: func(_ context.Context, req server.Request) error {
					if restrictListing.Load() && req.Pattern == "GET /api/v1/projects/{project}/tasks" {
						denials.Add(1)
						return errors.New("project enumeration disabled")
					}
					return nil
				}})
			}
			s, ctx := f.a, t.Context()
			const group = "20261209-paged-delivery-group"
			contributors, owners := integrationGroupCardsOf(t, f, group, []*remote.Session{s})
			taskID := contributors[0]
			f.credential = owners[0]
			if _, err := s.PublishCommit(ctx, f.first, taskID, f.commit, f.credential); err != nil {
				t.Fatal(err)
			}
			task, err := s.Project.Move(ctx, "", taskID, api.Move{State: "review", DeliveryCommit: f.commit}, f.credential.Claim())
			if err != nil {
				t.Fatal(err)
			}
			f.closeReviewPlan(task)
			ids := slices.Clone(contributors)
			for i := range api.RosterPartLimit {
				card, err := s.Project.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: fmt.Sprintf("withdraw-%03d", i), Title: "Withdraw work from group delivery", Language: "en"})
				if err != nil {
					t.Fatal(err)
				}
				text := strings.Replace(card.Text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
				_, err = s.Project.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
				if err != nil {
					t.Fatal(err)
				}
				_, err = s.Project.Move(ctx, "", card.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "withdraw scope", Decision: "withdraw-scope"}, nil)
				if err != nil {
					t.Fatal(err)
				}
				ids = append(ids, card.TaskID)
			}
			_, err = s.AcquireCoordinator(ctx, board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "paged-group", Basis: "deliver the complete group", Members: ids}, "coordinate the group")
			if err != nil {
				t.Fatal(err)
			}
			opts := remote.IntegrationOptions{OperationID: "paged-real-git", Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: f.commit, GroupID: group, Decision: "publish reviewed work"}
			if transport == "origin" {
				var mu sync.Mutex
				parts := 0
				upload := ""
				f.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
					if !strings.HasSuffix(r.URL.Path, "/parts") {
						return false
					}
					mu.Lock()
					defer mu.Unlock()
					if upload == "" {
						upload = r.URL.Path
					} else if upload != r.URL.Path {
						t.Errorf("resume changed frozen upload: %s", r.URL.Path)
					}
					parts++
					if parts == 2 {
						w.WriteHeader(http.StatusServiceUnavailable)
						fmt.Fprint(w, `{"code":"not_ready","message":"upload interrupted"}`)
						return true
					}
					return false
				}
				if _, err := s.Integrate(ctx, f.first, opts); !api.IsCode(err, api.CodeNotReady) {
					t.Fatalf("expected interrupted second page: %v", err)
				}
				f.restartServer(31 * time.Second)
				restrictListing.Store(true)
			}
			result, err := s.Integrate(ctx, f.first, opts)
			if err != nil || result.Phase != "integrated" || result.ObservedTarget != f.commit {
				t.Fatalf("integration %s %s: %v", result.Phase, result.ObservedTarget, err)
			}
			if transport == "origin" && denials.Load() < 2 {
				t.Fatalf("expected restricted reads during ticket refresh and after grant, got %d", denials.Load())
			}
			restrictListing.Store(false)
			var roster []string
			for _, m := range result.Request.Members {
				roster = append(roster, m.TaskID)
				if (m.TaskID == taskID) != (m.DeliveryCommit == f.commit) || m.TaskID != taskID && m.DeliveryCommit != "" {
					t.Fatalf("unexpected contribution from %s", m.TaskID)
				}
			}
			if !slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(roster))) {
				t.Fatal("Git delivery did not freeze the complete group")
			}
			target := f.bare
			if transport == "local" {
				target = f.second
			}
			if got := deliveryGit(t, target, "rev-parse", opts.TargetRef); got != f.commit {
				t.Fatalf("target %s, want %s", got, f.commit)
			}
			if transport == "local" && deliveryGit(t, f.bare, "rev-parse", opts.TargetRef) != f.base {
				t.Fatal("local delivery changed the decoy origin")
			}
			again, err := s.Integrate(ctx, f.first, opts)
			if err != nil || again.Request.ExecutionID != result.Request.ExecutionID || again.ObservedTarget != result.ObservedTarget {
				t.Fatal("replay did not return the original integration", err)
			}
			f.completeGroupMembers(contributors, owners)
			list, err := s.Project.ListWithOptions(ctx, api.TaskListOptions{Group: group})
			if err != nil || len(list.Tasks) != len(ids) {
				t.Fatalf("final roster: %d, %v", len(list.Tasks), err)
			}
			for _, member := range list.Tasks {
				if member.TaskID == taskID {
					if member.State != "done" || member.Result != "completed" {
						t.Fatal("contributor failed to complete", member.TaskID)
					}
				} else if member.State != "archived" || member.Result != "cancelled" {
					t.Fatal("lost cancellation", member.TaskID)
				}
			}
		})
	}
}

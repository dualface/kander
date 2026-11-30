package remote_test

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
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/remote"
)

// Local sessions share one checkout and client home, as the local binding
// requires. The optional origin is a decoy whose refs must remain unchanged.
func newLocalIntegrationFixture(t *testing.T, origin bool) *integrationFixture {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	f := &integrationFixture{t: t, root: t.TempDir()}
	f.isolateGit()
	f.first, f.second = filepath.Join(f.root, "task"), filepath.Join(f.root, "main")
	deliveryGit(t, f.root, "init", "-b", "v2", f.second)
	f.base = commitFile(t, f.second, "work.txt", "base\n", "base")
	commitFile(t, f.second, "untouched.txt", "base\n", "untouched")
	f.base = deliveryGit(t, f.second, "rev-parse", "HEAD")
	if origin {
		f.bare = filepath.Join(f.root, "decoy.git")
		deliveryGit(t, f.root, "clone", "--bare", f.second, f.bare)
		deliveryGit(t, f.second, "remote", "add", "origin", f.bare)
	}
	deliveryGit(t, f.second, "worktree", "add", "-b", "task/local", f.first, f.base)
	f.commit = commitFile(t, f.first, "work.txt", "delivery\n", "delivery")
	home := filepath.Join(shortTempDir(t), "client")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(home, "client-id"), []byte("host-a\n"), 0600); err != nil {
		t.Fatal(err)
	}
	binding, err := remote.ResolveRepositoryBinding(t.Context(), home, f.second, true)
	if err != nil {
		t.Fatal(err)
	}
	c, err := client.New(localInitService(t), "host-a")
	if err != nil {
		t.Fatal(err)
	}
	info, err := c.RegisterBinding(t.Context(), api.RegisterProject{Name: "local-integration", Local: binding.Local, Mode: "local"})
	if err != nil {
		t.Fatal(err)
	}
	f.a = &remote.Session{Client: c, Project: c.Project(info.ID), Info: info, ServerURL: c.ServerURL(), Home: home, WorkerStarter: func(string) error { return nil }}
	f.b = f.a
	return f
}

func TestLocalStandaloneIntegrationAndCleanup(t *testing.T) {
	for _, origin := range []bool{false, true} {
		t.Run(map[bool]string{false: "no-origin", true: "decoy-origin"}[origin], func(t *testing.T) {
			f := newLocalIntegrationFixture(t, origin)
			before := ""
			if origin {
				before = deliveryGit(t, f.bare, "for-each-ref", "--format=%(objectname) %(refname)")
			}
			card := f.claimedTask()
			f.credential.Worktree = f.first
			if err := f.a.SaveCredential(f.credential); err != nil {
				t.Fatal(err)
			}
			if _, err := f.a.PublishBaseline(t.Context(), f.first, card.TaskID, f.base, f.credential); err != nil {
				t.Fatal(err)
			}
			f.closeReviewPlan(card)
			f.moveIntoReview()
			for _, sha := range []string{f.base, f.commit} {
				ref := "refs/kander/evidence/" + f.a.Info.ID + "/" + card.TaskID + "/g1/" + sha
				if got := deliveryGit(t, f.second, "rev-parse", ref); got != sha {
					t.Fatal(got)
				}
			}
			if err := os.WriteFile(filepath.Join(f.second, "untouched.txt"), []byte("user changes\n"), 0600); err != nil {
				t.Fatal(err)
			}
			status := deliveryGit(t, f.second, "status", "--porcelain")
			result, err := f.a.Integrate(t.Context(), f.first, f.options("local-deliver"))
			if err != nil {
				t.Fatal(err)
			}
			if head := deliveryGit(t, f.second, "rev-parse", "HEAD"); head != f.commit {
				t.Fatal(head)
			}
			if after := deliveryGit(t, f.second, "status", "--porcelain"); after != status {
				t.Fatalf("status: %s -> %s", status, after)
			}
			if data, err := os.ReadFile(filepath.Join(f.second, "untouched.txt")); err != nil || string(data) != "user changes\n" {
				t.Fatalf("content %q %v", data, err)
			}
			f.complete(result)
			report := f.a.CleanTaskEvidence(t.Context(), card.TaskID, f.first)
			if report.Err != nil || len(report.Kept) > 0 {
				t.Fatalf("cleanup: %+v", report)
			}
			if refs := deliveryGit(t, f.second, "for-each-ref", "--format=%(refname)", "refs/kander/evidence/"); refs != "" {
				t.Fatal(refs)
			}
			if refs := deliveryGit(t, f.second, "for-each-ref", "--format=%(refname)", "refs/heads/kander/"); refs != "" {
				t.Fatal(refs)
			}
			if origin && before != deliveryGit(t, f.bare, "for-each-ref", "--format=%(objectname) %(refname)") {
				t.Fatal("local lifecycle changed origin refs")
			}
		})
	}
}

func TestLocalIntegrationRetriesTheSameOperationAfterCheckoutObstruction(t *testing.T) {
	f := newLocalIntegrationFixture(t, false)
	f.closeReviewPlan(f.claimedTask())
	f.credential.Worktree = f.first
	if err := f.a.SaveCredential(f.credential); err != nil {
		t.Fatal(err)
	}
	f.moveIntoReview()
	file := filepath.Join(f.second, "work.txt")
	if err := os.WriteFile(file, []byte("user changes\n"), 0600); err != nil {
		t.Fatal(err)
	}
	index := deliveryGit(t, f.second, "ls-files", "--stage")
	opts := f.options("retry-local-obstruction")
	_, err := f.a.Integrate(t.Context(), f.first, opts)
	if code, message := command.Describe(err); code != "integration_target_checkout_blocked" || !strings.Contains(message, f.second) {
		t.Fatalf("refusal: %s %s (%v)", code, message, err)
	}
	if head := deliveryGit(t, f.second, "rev-parse", "HEAD"); head != f.base {
		t.Fatal(head)
	}
	if after := deliveryGit(t, f.second, "ls-files", "--stage"); after != index {
		t.Fatal("index changed")
	}
	if data, err := os.ReadFile(file); err != nil || string(data) != "user changes\n" {
		t.Fatalf("content %q %v", data, err)
	}
	// This test owns the fixture file; simulate the user resolving its change.
	if err := os.WriteFile(file, []byte("base\n"), 0600); err != nil {
		t.Fatal(err)
	}
	result, err := f.a.Integrate(t.Context(), f.first, opts)
	if err != nil || result.Phase != "integrated" {
		t.Fatalf("retry %+v %v", result, err)
	}
}

func TestLocalGroupInitializeAssembleDeliverAndDone(t *testing.T) {
	f := newLocalIntegrationFixture(t, false)
	group := "20261130-local-transport-group"
	ids, owners := integrationGroupCardsOf(t, f, group, []*remote.Session{f.a, f.a})
	if _, err := f.a.AcquireCoordinator(t.Context(), board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "local-group-session", Basis: "local group test", Members: ids}, "local group test"); err != nil {
		t.Fatal(err)
	}
	opts := remote.IntegrationOptions{OperationID: "local-initialize", Purpose: "initialize", TargetRef: "refs/heads/group/" + group, Commit: f.base, GroupID: group, Decision: "local group test"}
	if _, err := f.a.Integrate(t.Context(), f.first, opts); err != nil {
		t.Fatal(err)
	}
	// The group branch is checked out, exercising the same safe advancement path.
	groupDir := filepath.Join(f.root, "group")
	deliveryGit(t, f.second, "worktree", "add", groupDir, "group/"+group)
	secondWorktree := filepath.Join(f.root, "second-member")
	deliveryGit(t, f.first, "worktree", "add", "-b", "task/local-second", secondWorktree, f.commit)
	for i := range owners {
		owners[i].Worktree = []string{f.first, secondWorktree}[i]
		if err := f.a.SaveCredential(owners[i]); err != nil {
			t.Fatal(err)
		}
		if _, err := f.a.MoveTask(t.Context(), ids[i], api.Move{State: "review", DeliveryCommit: f.commit}); err != nil {
			t.Fatal(err)
		}
	}

	opts.OperationID, opts.Purpose, opts.Commit, opts.Contributors = "local-assemble", "assemble", f.commit, ids
	if _, err := f.a.Integrate(t.Context(), f.first, opts); err != nil {
		t.Fatal(err)
	}
	// Use the coordinator's authority to close the two-member fixture plan.
	plan := board.ReviewPlan{Schema: 1, PlanID: "local-group-plan", Sealed: true, Author: "coordinator", Basis: "local transport fixture", CWD: "project:" + f.a.Info.ID, ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: "local-group-batch", TaskIDs: ids, Base: f.base, TargetCommit: f.commit, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: fixture"}}}}
	proof, err := f.a.ReviewAuthority(t.Context(), "review-plan", plan, ids)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Project.ReviewPlan(t.Context(), "", plan, proof); err != nil {
		t.Fatal(err)
	}
	raw, err := f.a.Project.ReviewBatchView(t.Context(), "local-group-batch")
	if err != nil {
		t.Fatal(err)
	}
	var view board.ReviewBatchView
	if err := json.Unmarshal(raw, &view); err != nil {
		t.Fatal(err)
	}
	request := board.ReviewCloseRequest{BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	if err != nil {
		t.Fatal(err)
	}
	body := map[string]any{"request": request, "evidence": board.ReviewGitEvidence{CWD: plan.CWD, Head: f.commit, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}}
	proof, err = f.a.ReviewAuthority(t.Context(), "review-close:local-group-batch", body, ids)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := f.a.Project.ReviewClose(t.Context(), "", body, proof); err != nil {
		t.Fatal(err)
	}
	opts.OperationID, opts.Purpose, opts.TargetRef, opts.Contributors = "local-group-deliver", "deliver", "refs/heads/v2", nil
	result, err := f.a.Integrate(t.Context(), f.first, opts)
	if err != nil {
		t.Fatal(err)
	}
	if result.ObservedTarget != f.commit {
		t.Fatal(result.ObservedTarget)
	}
	f.second = secondWorktree
	f.completeGroupMembers(ids, owners)
	if report := f.a.CleanGroupEvidence(t.Context(), group, f.first); report.Err != nil || len(report.Kept) > 0 {
		t.Fatalf("cleanup %+v", report)
	}
}

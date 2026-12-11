package server_test

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
)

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
	return issue.ResultRemote{
		SourceKey:    p.sourceKey,
		IssueID:      int64(number),
		State:        p.state,
		StateVersion: p.stateVersion,
		Revision:     "first",
		ActorID:      p.actorID,
		Comments:     append([]issue.ResultComment(nil), p.comments...),
	}, nil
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

// TestIssueResultCoupledWithNormalGroupDelivery couples the real two-member
// group delivery fixture (working -> review -> coordinator integrate -> done)
// directly to issue work-set admission, per-member large-card report gating,
// publication, authorized close, and separate read-back of board members and
// central issue state.
func TestIssueResultCoupledWithNormalGroupDelivery(t *testing.T) {
	ctx := t.Context()
	repo := issue.Repository{Host: "github.com", Owner: "test", Name: "repo", URL: "https://github.com/test/repo"}
	var imported issue.ImportResult
	var query api.IssueResultQuery

	w := testGroupProgress(t, false, false, func(w *coordWorld) {
		hostA := w.f.project("host-a")
		snap, err := issue.BuildImportSnapshot(issue.IssueSnapshot{
			Repository: repo, Number: 42, Title: "Deliver grouped work for issue",
			URL:   "https://github.com/test/repo/issues/42",
			State: "open", CreatedAt: time.Now(), UpdatedAt: time.Now(), FetchedAt: time.Now(),
		})
		if err != nil {
			t.Fatal(err)
		}
		encoded, err := issue.MarshalImportSnapshot(snap)
		if err != nil {
			t.Fatal(err)
		}
		rawImport, err := hostA.ImportIssue(ctx, "group-issue-import", api.IssueImport{Snapshot: encoded, Language: "en"})
		if err != nil {
			t.Fatal(err)
		}
		if err := json.Unmarshal(rawImport, &imported); err != nil {
			t.Fatal(err)
		}
		// Complete the anchor card through real board transitions (backlog -> todo -> working -> done).
		anchorCard, err := hostA.Show(ctx, imported.TaskID)
		if err != nil {
			t.Fatal(err)
		}
		anchorText := strings.ReplaceAll(anchorCard.Text, "<FILL_IN>", "filled")
		anchorText = strings.Replace(anchorText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		anchorText = strings.Replace(anchorText, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		anchorText = strings.Replace(anchorText, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: verified\n", 1)
		anchorText = strings.Replace(anchorText, "## SUMMARY", "## SUMMARY\n\nGroup delivery resolved the issue. Verified: go test ./...\n", 1)
		if _, err := hostA.PutDocument(ctx, "anchor-prep", imported.TaskID, api.Document{
			Path: "spec.md", Text: anchorText, ExpectedRevision: anchorCard.Revision,
		}, nil); err != nil {
			t.Fatal(err)
		}
		if _, err := hostA.Move(ctx, "anchor-todo", imported.TaskID, api.Move{State: "todo"}, nil); err != nil {
			t.Fatal(err)
		}
		anchorGrant, err := claim(t, hostA, imported.TaskID, "host-a")
		if err != nil {
			t.Fatal(err)
		}
		prepareCompletableCard(t, hostA, anchorGrant)
		closeNoDeliveryPlan(t, hostA, anchorGrant, "")
		anchorProof := &client.Claim{Token: anchorGrant.Token, Generation: anchorGrant.Claim.Generation}
		if _, err := hostA.Move(ctx, "anchor-done", imported.TaskID, api.Move{State: "done", Result: "completed"}, anchorProof); err != nil {
			t.Fatal(err)
		}
		// Bind both live group members (still in review/) to the issue work set before wrap-up.
		sourceLine := "SOURCE_ISSUE: " + imported.SourceKey + " (anchor: " + imported.TaskID + ")\n"
		for i, id := range w.tasks {
			card := w.show(id)
			holder := w.holder(i)
			updated := strings.Replace(card.Text, "## DISCUSSION\n", "## DISCUSSION\n\n"+sourceLine, 1)
			if _, err := w.hosts[i].PutDocument(ctx, "bind-group-"+id, id, api.Document{
				Path: "spec.md", Text: updated, ExpectedRevision: card.Revision,
			}, &holder); err != nil {
				t.Fatal(err)
			}
		}
		// Before group wrap-up completes, both group members are still in review/: service must refuse admission.
		query = api.IssueResultQuery{SourceKey: imported.SourceKey, TaskID: imported.TaskID}
		if _, err := hostA.IssueResult(ctx, query); err == nil {
			t.Fatal("service admitted group work set before group members completed wrap-up into done/")
		}
	})
	hostA := w.f.project("host-a")

	// Run the full issue result workflow (inspect -> apply -> decide yes with Reconsider=false)
	// over the admitted 3-card work set (anchor + 2 group-delivered members).
	cA, err := client.New(w.f.http.URL, "host-a")
	if err != nil {
		t.Fatal(err)
	}
	home := filepath.Join(t.TempDir(), "client-home")
	if err := os.MkdirAll(home, 0700); err != nil {
		t.Fatal(err)
	}
	info, err := cA.ProjectByName(ctx, "demo")
	if err != nil {
		t.Fatal(err)
	}
	sess := &remote.Session{
		Client: cA, Project: hostA, Info: info, ServerURL: w.f.http.URL, Home: home,
	}
	localRoot, err := sess.LocalDataRoot()
	if err != nil {
		t.Fatal(err)
	}
	issueCtx := issue.WithRemoteResult(ctx, sess, t.TempDir())
	prov := &groupIssueStubProvider{repo: repo, sourceKey: imported.SourceKey, state: "open", stateVersion: "open-v1", actorID: 7}
	view, err := issue.InspectResult(issueCtx, prov, localRoot, repo, 42, imported.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if len(view.Cards) != 3 {
		t.Fatalf("expected 3 admitted work-set cards (anchor + 2 group members), got %d", len(view.Cards))
	}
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
	if err != nil || prov.posts != 1 {
		t.Fatalf("publish group issue result: %+v %v posts=%d", pub, err, prov.posts)
	}
	view, err = issue.InspectResult(issueCtx, prov, localRoot, repo, 42, imported.TaskID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := issue.DecideResult(issueCtx, prov, localRoot, repo, 42, imported.TaskID, issue.ResultDecision{
		Token: view.Token, Version: pub.Version, Decision: "yes", UserReference: "group-close-v1",
	}); err != nil || prov.closes != 1 {
		t.Fatalf("close group issue result: %v closes=%d", err, prov.closes)
	}

	// Independently read back every group member's board terminal state and the central issue record.
	for _, id := range append([]string{imported.TaskID}, w.tasks[:]...) {
		card, err := hostA.Show(ctx, id)
		if err != nil || card.State != "done" || strings.TrimSpace(board.MetadataFrom(card.Text, board.FieldResult)) != "completed" {
			t.Fatalf("board read-back for %s: state=%s err=%v", id, card.State, err)
		}
	}
	central, err := hostA.IssueResult(ctx, query)
	if err != nil || central.Revision == 0 {
		t.Fatalf("central issue read-back: rev=%d err=%v", central.Revision, err)
	}
	var store issue.ResultStore
	if err := json.Unmarshal(central.Store, &store); err != nil {
		t.Fatal(err)
	}
	rec := store.Records[pub.Version]
	if rec == nil || rec.Status != "published" || len(rec.Decisions) != 1 || rec.Decisions[0].Status != "closed" {
		t.Fatalf("central persisted group issue record: %+v", rec)
	}
}

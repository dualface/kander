package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestIssueResultCannotInferPublicationFromAnAbsentComment(t *testing.T) {
	t.Parallel()
	for _, cut := range []string{"before-post", "accepted-invisible"} {
		t.Run(cut, func(t *testing.T) {
			f := newIssueResultFixture(t)
			before := f.inspect(f.ctxA, f.rootA)
			wantPosts := 0
			if cut == "before-post" {

				f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
					if !strings.HasSuffix(r.URL.Path, "/issues/results/save") {
						return false
					}
					response := httptest.NewRecorder()
					next.ServeHTTP(response, r)
					testassert.CheckEq(t, response.Code, http.StatusOK, "save intent: %d %s", response.Code, response.Body.String())

					w.WriteHeader(http.StatusServiceUnavailable)
					return true
				}
			} else {
				f.provider.postUnknown = true
				wantPosts = 1
			}
			testassert.Err(t, testassert.ErrOf(issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(before))), "lost response returned success")

			f.intercept = nil
			testassert.False(t, f.provider.posts != wantPosts || len(f.provider.value.Comments) != wantPosts, "cut failed: calls=%d comments=%v", f.provider.posts, f.provider.value.Comments)

			var accepted issue.ResultComment
			if wantPosts == 1 {
				accepted = f.provider.value.Comments[0]
			}
			f.provider.value.Comments = nil
			unseen := f.inspect(f.ctxB, f.rootB)
			testassert.Eq(t, len(unseen.Records), 1, "recovered %d intents", len(unseen.Records))

			for version, intent := range unseen.Records {
				testassert.False(t, intent.Status != "uncertain" || intent.CommentID != 0 || intent.ActorID != 7 || !strings.Contains(intent.Body, "<!-- kander-result:"), "unexpected intent: %+v", intent)

				original, err := json.Marshal(intent)
				testassert.NoErr(t, err)

				f.provider.value.Comments = []issue.ResultComment{{ID: 201, AuthorID: intent.ActorID + 1, Body: intent.Body}, {ID: 202, AuthorID: intent.ActorID, Body: intent.Body + "x"}, {ID: 0, AuthorID: intent.ActorID, Body: intent.Body}}

				again := f.inspect(f.ctxB, f.rootB)
				got, err := json.Marshal(again.Records[version])
				testassert.False(t, err != nil || string(got) != string(original), "unrelated observation changed the intent: %s, %v", got, err)

				_, err = issue.ApplyResult(f.ctxB, f.provider, f.rootB, f.repo, 42, f.cardID, resultFixtureProposal(again))
				testassert.False(t, err == nil || f.provider.posts != wantPosts || f.provider.closes != 0, "uncertain retry: error=%v posts=%d closes=%d", err, f.provider.posts, f.provider.closes)

				if wantPosts == 1 {

					f.provider.value.Comments = append(f.provider.value.Comments[:2], accepted)
					settled := f.inspect(f.ctxB, f.rootB).Records[version]
					testassert.False(t, settled == nil || settled.Status != "published" || settled.CommentID != accepted.ID || settled.Body != intent.Body || f.provider.posts != 1 || len(settled.Decisions) != 0, "visible original: %+v", settled)
				}
			}
		})
	}
}

func TestIssueCloseUncertaintySurvivesRestartBeforeOrAfterProviderCall(t *testing.T) {
	t.Parallel()
	for _, cut := range []string{"before-close", "accepted-invisible"} {
		t.Run(cut, func(t *testing.T) {
			f := newIssueResultFixture(t)
			result, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(f.inspect(f.ctxA, f.rootA)))
			testassert.NoErr(t, err)

			before := f.inspect(f.ctxA, f.rootA)
			q := issue.ResultDecision{Version: result.Version, Token: before.Token, Decision: "yes", UserReference: "initial approval"}
			count := 0
			if cut == "before-close" {
				f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
					if !strings.HasSuffix(r.URL.Path, "/issues/results/save") {
						return false
					}
					response := httptest.NewRecorder()
					next.ServeHTTP(response, r)
					testassert.CheckEq(t, response.Code, http.StatusOK, "close intent save: %d %s", response.Code, response.Body.String())

					w.WriteHeader(http.StatusServiceUnavailable)
					return true
				}
			} else {
				count = 1
				f.provider.closeUnknown = true
			}
			_, err = issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, q)
			testassert.False(t, err == nil || f.provider.closes != count, "close cut: err=%v provider calls=%d", err, f.provider.closes)

			ctx, _ := restartIssueResultServer(t, f)

			f.provider.value.State, f.provider.value.StateVersion = "open", before.Remote.StateVersion
			observed := f.inspect(ctx, f.rootB)
			entries := observed.Records[result.Version].Decisions
			testassert.False(t, len(entries) != 1 || entries[0].Status != "uncertain" || entries[0].UserReference != q.UserReference || entries[0].StateVersion != before.Remote.StateVersion || entries[0].Decision != "yes", "lost or replaced consent: %+v", entries)

			q.Token = observed.Token
			_, err = issue.DecideResult(ctx, f.provider, f.rootB, f.repo, 42, f.cardID, q)
			testassert.False(t, err == nil || !strings.Contains(err.Error(), "uncertain") || f.provider.closes != count, "retried an uncertain close: err=%v calls=%d", err, f.provider.closes)

			expected := entries[0]
			if cut == "accepted-invisible" {
				f.provider.value.State, f.provider.value.StateVersion = "closed", "42:closed"
				expected.Status = "observed-closed"
			} else {

				f.provider.value.StateVersion = "42:reopened"
				expected.Status = "superseded"
			}
			observed = f.inspect(ctx, f.rootB)
			entries = observed.Records[result.Version].Decisions
			testassert.False(t, len(entries) != 1 || entries[0] != expected || f.provider.closes != count || f.provider.posts != 1, "incorrect settlement: %+v calls=%d", entries, f.provider.closes)
		})
	}
}

func TestIssueResultCounterexamplesAndFixedSuffixes(t *testing.T) {
	t.Parallel()
	t.Run("equivalent-requires-observed-comment", func(t *testing.T) {
		f := newIssueResultFixture(t)
		view := f.inspect(f.ctxA, f.rootA)
		prop := resultFixtureProposal(view)
		prop.EquivalentCommentID = 1
		if _, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, prop); err == nil || f.provider.posts != 0 {
			t.Fatalf("absent equivalent comment accepted: err=%v posts=%d", err, f.provider.posts)
		}
		f.provider.value.Comments = []issue.ResultComment{{ID: 1, AuthorID: 9, Body: "existing equivalent summary"}}
		view = f.inspect(f.ctxA, f.rootA)
		prop = resultFixtureProposal(view)
		prop.EquivalentCommentID = 1
		rec, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, prop)
		testassert.False(t, err != nil || rec.Status != "equivalent" || rec.CommentID != 1 || f.provider.posts != 0, "observed equivalent comment failed: rec=%+v err=%v posts=%d", rec, err, f.provider.posts)
	})

	t.Run("evidence-change-requires-reassess-before-decide", func(t *testing.T) {
		f := newIssueResultFixture(t)
		view := f.inspect(f.ctxA, f.rootA)
		pub, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(view))
		testassert.False(t, err != nil || f.provider.posts != 1, "initial publish: %+v %v", pub, err)

		card, err := f.a.Project.Show(t.Context(), f.cardID)
		testassert.NoErr(t, err)

		updated := card.Text + "\nExtra verified note for reassessment.\n"
		testassert.NoErr(t, testassert.ErrOf(f.a.Project.PutDocument(t.Context(), "update-done-summary", f.cardID, api.Document{Path: "spec.md", Text: updated, ExpectedRevision: card.Revision}, nil)))

		afterChange := f.inspect(f.ctxA, f.rootA)
		testassert.NotEq(t, afterChange.Token, view.Token, "expected observation token to change after editing spec.md: %s", afterChange.Token)

		dec := issue.ResultDecision{Token: afterChange.Token, Version: pub.Version, Decision: "yes", UserReference: "close without reassess"}
		if _, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, dec); err == nil || f.provider.closes != 0 {
			t.Fatalf("stale-digest decide succeeded without reassess: err=%v closes=%d", err, f.provider.closes)
		}

		reassessed, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(afterChange))
		testassert.False(t, err != nil || reassessed.Status != "published" || reassessed.Version != pub.Version || f.provider.posts != 1, "reassess failed: %+v %v posts=%d", reassessed, err, f.provider.posts)

		afterReassess := f.inspect(f.ctxA, f.rootA)
		dec.Token = afterReassess.Token
		dec.UserReference = "close after reassess"
		closed, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, dec)
		testassert.False(t, err != nil || f.provider.closes != 1 || len(closed.Decisions) != 1 || closed.Decisions[0].Status != "closed", "decide after reassess failed: %+v %v closes=%d", closed, err, f.provider.closes)
	})
}

func TestIssueResultMissingLargeReportBlocksAndRestartReadsBothEnds(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)

	orig, err := f.a.Project.Show(t.Context(), f.cardID)
	testassert.NoErr(t, err)

	largeAnchorSpec := strings.Replace(orig.Text, "- SIZE: small", "- SIZE: large", 1)
	testassert.NotEq(t, largeAnchorSpec, orig.Text, "fixture spec.md did not contain - SIZE: small")

	anchorUpdated, err := f.a.Project.PutDocument(t.Context(), "set-anchor-large", f.cardID, api.Document{Path: "spec.md", Text: largeAnchorSpec, ExpectedRevision: orig.Revision, ContractDecision: "test: upgrade anchor to large"}, nil)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.PutDocument(t.Context(), "add-anchor-report", f.cardID, api.Document{Path: "report.md", Text: "Anchor implemented and verified\n", ExpectedRevision: anchorUpdated.Revision}, nil)))

	sibling, err := f.b.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "group-sibling-delivery", Title: "Complete sibling issue work", Language: "en"})
	testassert.NoErr(t, err)

	sibText := strings.ReplaceAll(sibling.Text, "<FILL_IN>", "filled")
	sibText = strings.Replace(sibText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	sibText = strings.Replace(sibText, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	sibText = strings.Replace(sibText, "## DISCUSSION\n", "## DISCUSSION\n\nSOURCE_ISSUE: "+f.sourceKey+" (anchor: "+f.cardID+")\nSELF_REVIEW: verified\n", 1)
	testassert.NoErr(t, testassert.ErrOf(f.b.Project.PutDocument(t.Context(), "bind-sibling", sibling.TaskID, api.Document{Path: "spec.md", Text: sibText, ExpectedRevision: sibling.Revision}, nil)))

	query := api.IssueResultQuery{SourceKey: f.sourceKey, TaskID: f.cardID}
	testassert.Err(t, testassert.ErrOf(f.a.Project.IssueResult(t.Context(), query)), "service admitted work set while sibling card is still in backlog")
	testassert.NoErr(t, testassert.ErrOf(f.b.Project.Move(t.Context(), "sibling-todo", sibling.TaskID, api.Move{State: "todo"}, nil)))

	sibProj := f.b.Client.Project(f.infoID)
	grant, err := sibProj.Claim(t.Context(), "sibling-claim", sibling.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "result-b", ExecutionID: "sibling-exec", Owner: "codex"})
	testassert.NoErr(t, err)

	completeSiblingNoDelivery(t, sibProj, grant)
	proof := &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	sibDone, err := sibProj.Move(t.Context(), "sibling-done", sibling.TaskID, api.Move{State: "done", Result: "completed"}, proof)
	testassert.False(t, err != nil || sibDone.State != "done", "sibling move done failed: %+v %v", sibDone, err)

	sibShown, err := f.b.Project.Show(t.Context(), sibling.TaskID)
	testassert.NoErr(t, err)

	largeSibSpec := strings.Replace(sibShown.Text, "- DIFFICULTY: standard", "- DIFFICULTY: hard", 1)
	largeSibSpec = strings.Replace(largeSibSpec, "- SCALE: S", "- SCALE: M", 1)
	testassert.NotEq(t, largeSibSpec, sibShown.Text, "sibling spec.md did not contain standard/S assessment fields")

	sibUpdated, err := f.b.Project.PutDocument(t.Context(), "set-sibling-large", sibling.TaskID, api.Document{Path: "spec.md", Text: largeSibSpec, ExpectedRevision: sibShown.Revision, ContractDecision: "test: upgrade sibling to large"}, nil)
	testassert.NoErr(t, err)
	testassert.Err(t, testassert.ErrOf(f.a.Project.IssueResult(t.Context(), query)), "service admitted work set when completed large sibling lacked report.md")
	testassert.NoErr(t, testassert.ErrOf(f.b.Project.PutDocument(t.Context(), "add-sibling-report", sibling.TaskID, api.Document{Path: "report.md", Text: "Sibling implemented and verified\n", ExpectedRevision: sibUpdated.Revision}, nil)))

	view := f.inspect(f.ctxA, f.rootA)
	testassert.Eq(t, len(view.Cards), 2, "expected 2 admitted work-set cards (anchor + sibling), got %d", len(view.Cards))

	pub, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(view))
	testassert.False(t, err != nil || f.provider.posts != 1, "publish after sibling report added: %+v %v", pub, err)

	view = f.inspect(f.ctxA, f.rootA)
	if _, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, issue.ResultDecision{Token: view.Token, Version: pub.Version, Decision: "yes", UserReference: "authorized close"}); err != nil || f.provider.closes != 1 {
		t.Fatalf("authorized close: %v closes=%d", err, f.provider.closes)
	}
	_, reopened := restartIssueResultServer(t, f)
	for _, id := range []string{f.cardID, sibling.TaskID} {
		card, err := reopened.Project.Show(t.Context(), id)
		testassert.False(t, err != nil || card.State != "done" || strings.TrimSpace(board.MetadataFrom(card.Text, board.FieldResult)) != "completed", "board read-back after restart for %s: state=%s err=%v", id, card.State, err)
	}
	central, err := reopened.Project.IssueResult(t.Context(), query)
	testassert.False(t, err != nil || central.Revision == 0, "central issue read-back after restart: rev=%d err=%v", central.Revision, err)

	var store issue.ResultStore
	testassert.NoErr(t, json.Unmarshal(central.Store, &store))

	rec := store.Records[pub.Version]
	testassert.False(t, rec == nil || rec.Status != "published" || len(rec.Decisions) != 1 || rec.Decisions[0].Status != "closed", "restarted central record: %+v", rec)
}

func TestIssueResultReopenedRefusesOldConsentReferenceWithFreshToken(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)
	view := f.inspect(f.ctxA, f.rootA)
	pub, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(view))
	testassert.False(t, err != nil || f.provider.posts != 1, "publish: %+v %v", pub, err)

	view = f.inspect(f.ctxA, f.rootA)
	closed1, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, issue.ResultDecision{Token: view.Token, Version: pub.Version, Decision: "yes", UserReference: "close-consent-v1"})
	testassert.False(t, err != nil || f.provider.closes != 1 || len(closed1.Decisions) != 1 || closed1.Decisions[0].Status != "closed", "initial close: %+v %v closes=%d", closed1, err, f.provider.closes)

	f.provider.mu.Lock()
	f.provider.value.State = "open"
	f.provider.value.StateVersion = "v2"
	f.provider.mu.Unlock()
	reopenedView := f.inspect(f.ctxA, f.rootA)
	testassert.NotEq(t, reopenedView.Token, view.Token, "expected fresh observation token after reopen: %s", reopenedView.Token)

	if _, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, issue.ResultDecision{Token: reopenedView.Token, Version: pub.Version, Decision: "yes", UserReference: "close-consent-v1"}); err == nil || !strings.Contains(err.Error(), "old close consent cannot be reused") || f.provider.closes != 1 {
		t.Fatalf("reopened reuse of old consent reference must be refused without closing: err=%v closes=%d", err, f.provider.closes)
	}

	closed2, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, issue.ResultDecision{Token: reopenedView.Token, Version: pub.Version, Decision: "yes", UserReference: "close-consent-v2"})
	testassert.False(t, err != nil || f.provider.closes != 2 || len(closed2.Decisions) != 2 || closed2.Decisions[1].Status != "closed", "fresh consent after reopen failed: %+v %v closes=%d", closed2, err, f.provider.closes)
}

func TestIssueResultReopenedAcrossWorkVersionsRefusesOldConsentReference(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)
	viewA := f.inspect(f.ctxA, f.rootA)
	pubA, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(viewA))
	testassert.False(t, err != nil || f.provider.posts != 1, "publish A: %+v %v", pubA, err)

	viewA = f.inspect(f.ctxA, f.rootA)
	closedA, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, issue.ResultDecision{Token: viewA.Token, Version: pubA.Version, Decision: "yes", UserReference: "close-consent-A\u00a0"})
	testassert.False(t, err != nil || f.provider.closes != 1 || len(closedA.Decisions) != 1 || closedA.Decisions[0].UserReference != "close-consent-A\u00a0", "close A: %+v %v closes=%d", closedA, err, f.provider.closes)

	f.provider.mu.Lock()
	f.provider.value.State = "open"
	f.provider.value.StateVersion = "v2"
	f.provider.mu.Unlock()

	sibling, err := f.b.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "reopen-followup-sibling", Title: "Follow-up sibling after reopen", Language: "en"})
	testassert.NoErr(t, err)

	sibText := strings.ReplaceAll(sibling.Text, "<FILL_IN>", "filled")
	sibText = strings.Replace(sibText, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	sibText = strings.Replace(sibText, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	sibText = strings.Replace(sibText, "## DISCUSSION\n", "## DISCUSSION\n\nSOURCE_ISSUE: "+f.sourceKey+" (anchor: "+f.cardID+")\nSELF_REVIEW: verified\n", 1)
	testassert.NoErr(t, testassert.ErrOf(f.b.Project.PutDocument(t.Context(), "bind-followup-sibling", sibling.TaskID, api.Document{Path: "spec.md", Text: sibText, ExpectedRevision: sibling.Revision}, nil)))
	testassert.NoErr(t, testassert.ErrOf(f.b.Project.Move(t.Context(), "followup-todo", sibling.TaskID, api.Move{State: "todo"}, nil)))

	sibProj := f.b.Client.Project(f.infoID)
	sibGrant, err := sibProj.Claim(t.Context(), "followup-claim", sibling.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "result-b", ExecutionID: "followup-exec", Owner: "codex"})
	testassert.NoErr(t, err)

	completeSiblingNoDelivery(t, sibProj, sibGrant)
	sibProof := &client.Claim{Token: sibGrant.Token, Generation: sibGrant.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(sibProj.Move(t.Context(), "followup-done", sibling.TaskID, api.Move{State: "done", Result: "completed"}, sibProof)))

	viewB := f.inspect(f.ctxA, f.rootA)
	testassert.Eq(t, len(viewB.Cards), 2, "expected 2 work-set cards for B, got %d", len(viewB.Cards))

	pubB, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(viewB))
	testassert.False(t, err != nil || f.provider.posts != 2 || pubB.Version == pubA.Version, "publish B: pubA=%s pubB=%+v posts=%d err=%v", pubA.Version, pubB, f.provider.posts, err)

	reinspectedB := f.inspect(f.ctxA, f.rootA)

	for _, reused := range []string{"close-consent-A", "close-consent-A ", "close-consent-A\u00a0"} {
		if _, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, issue.ResultDecision{Token: reinspectedB.Token, Version: pubB.Version, Decision: "yes", UserReference: reused}); err == nil || !strings.Contains(err.Error(), "old close consent cannot be reused") || f.provider.closes != 1 {
			t.Fatalf("cross-version reuse of old consent reference %q must be refused: err=%v closes=%d", reused, err, f.provider.closes)
		}
	}

	if _, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, issue.ResultDecision{Token: reinspectedB.Token, Version: pubB.Version, Decision: "yes", UserReference: "\u00a0"}); err == nil || !strings.Contains(err.Error(), "explicit user decision and reference required") || f.provider.closes != 1 {
		t.Fatalf("NBSP-only reference must be refused without closing: err=%v closes=%d", err, f.provider.closes)
	}

	closedB, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, issue.ResultDecision{Token: reinspectedB.Token, Version: pubB.Version, Decision: "yes", UserReference: "close-consent-B"})
	testassert.False(t, err != nil || f.provider.closes != 2 || len(closedB.Decisions) != 1 || closedB.Decisions[0].Status != "closed", "fresh consent on Result B failed: %+v %v closes=%d", closedB, err, f.provider.closes)
}

func completeSiblingNoDelivery(t *testing.T, p *client.Project, grant api.ClaimGrant) {
	t.Helper()
	ctx := t.Context()
	own := &client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	card, err := p.Show(ctx, grant.Task.TaskID)
	testassert.NoErr(t, err)

	text := strings.ReplaceAll(card.Text, "- [ ]", "- [x]")
	testassert.NoErr(t, testassert.ErrOf(p.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, own)))
	testassert.NoErr(t, testassert.ErrOf(p.RecordResiduals(ctx, "", card.TaskID, api.ResidualRecord{None: true}, own)))

	cwd := FastTempDir(t)
	plan := map[string]any{
		"schema": 1, "sealed": true, "plan_id": "plan-" + grant.Task.TaskID,
		"author": "codex", "basis": "sibling delivery fixture", "cwd": cwd, "report_language": "en",
		"task_ids": []string{grant.Task.TaskID},
		"batches":  []map[string]any{{"batch_id": "batch-" + grant.Task.TaskID, "task_ids": []string{grant.Task.TaskID}, "base": "N/A", "target_commit": "N/A", "requirements": map[string]string{"PMQA": "N/A: test", "Security": "N/A: test"}}},
	}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewPlan(ctx, "", plan, own)))

	raw, err := p.ReviewAggregate(ctx, "", "batch-"+grant.Task.TaskID, own)
	testassert.NoErr(t, err)

	var view board.ReviewBatchView
	testassert.NoErr(t, json.Unmarshal(raw, &view))

	request := board.ReviewCloseRequest{
		BatchID: view.Batch.BatchID, ExpectedRevision: view.Batch.Revision,
		ViewHash: board.ReviewViewDigest(view), Author: "codex",
		Roles: map[string]board.ReviewRoleConclusion{}, ResolvedFailures: map[string]string{},
		Opinions: []board.ReviewOpinion{},
	}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(t, err)

	evidence := board.ReviewGitEvidence{CWD: cwd, Head: "N/A", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges, NotApplicable: "test"}
	testassert.NoErr(t, testassert.ErrOf(p.ReviewClose(ctx, "", map[string]any{"request": request, "evidence": evidence}, own)))
}

package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/issue"
)

func TestIssueResultCannotInferPublicationFromAnAbsentComment(t *testing.T) {
	for _, cut := range []string{"before-post", "accepted-invisible"} {
		t.Run(cut, func(t *testing.T) {
			f := newIssueResultFixture(t)
			before := f.inspect(f.ctxA, f.rootA)
			wantPosts := 0
			if cut == "before-post" {
				// The service commits the uncertain intent. Losing its response stops
				// ApplyResult before it can call PostResult.
				f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
					if !strings.HasSuffix(r.URL.Path, "/issues/results/save") {
						return false
					}
					response := httptest.NewRecorder()
					next.ServeHTTP(response, r)
					if response.Code != http.StatusOK {
						t.Errorf("save intent: %d %s", response.Code, response.Body.String())
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					return true
				}
			} else {
				f.provider.postUnknown = true
				wantPosts = 1
			}
			if _, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(before)); err == nil {
				t.Fatal("lost response returned success")
			}
			f.intercept = nil
			if f.provider.posts != wantPosts || len(f.provider.value.Comments) != wantPosts {
				t.Fatalf("cut failed: calls=%d comments=%v", f.provider.posts, f.provider.value.Comments)
			}
			var accepted issue.ResultComment
			if wantPosts == 1 {
				accepted = f.provider.value.Comments[0]
			}
			f.provider.value.Comments = nil
			unseen := f.inspect(f.ctxB, f.rootB)
			if len(unseen.Records) != 1 {
				t.Fatalf("recovered %d intents", len(unseen.Records))
			}
			for version, intent := range unseen.Records {
				if intent.Status != "uncertain" || intent.CommentID != 0 || intent.ActorID != 7 ||
					!strings.Contains(intent.Body, "<!-- kander-result:") {
					t.Fatalf("unexpected intent: %+v", intent)
				}
				original, err := json.Marshal(intent)
				if err != nil {
					t.Fatal(err)
				}
				f.provider.value.Comments = []issue.ResultComment{
					{ID: 201, AuthorID: intent.ActorID + 1, Body: intent.Body},
					{ID: 202, AuthorID: intent.ActorID, Body: intent.Body + "x"},
					{ID: 0, AuthorID: intent.ActorID, Body: intent.Body},
				}
				again := f.inspect(f.ctxB, f.rootB)
				got, err := json.Marshal(again.Records[version])
				if err != nil || string(got) != string(original) {
					t.Fatalf("unrelated observation changed the intent: %s, %v", got, err)
				}
				_, err = issue.ApplyResult(f.ctxB, f.provider, f.rootB, f.repo, 42, f.cardID, resultFixtureProposal(again))
				if err == nil || f.provider.posts != wantPosts || f.provider.closes != 0 {
					t.Fatalf("uncertain retry: error=%v posts=%d closes=%d", err, f.provider.posts, f.provider.closes)
				}
				if wantPosts == 1 {
					// The healthy listing has only positive IDs and contains the original once.
					f.provider.value.Comments = append(f.provider.value.Comments[:2], accepted)
					settled := f.inspect(f.ctxB, f.rootB).Records[version]
					if settled == nil || settled.Status != "published" || settled.CommentID != accepted.ID ||
						settled.Body != intent.Body || f.provider.posts != 1 || len(settled.Decisions) != 0 {
						t.Fatalf("visible original: %+v", settled)
					}
				}
			}
		})
	}
}

func TestIssueCloseUncertaintySurvivesRestartBeforeOrAfterProviderCall(t *testing.T) {
	for _, cut := range []string{"before-close", "accepted-invisible"} {
		t.Run(cut, func(t *testing.T) {
			f := newIssueResultFixture(t)
			result, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(f.inspect(f.ctxA, f.rootA)))
			if err != nil {
				t.Fatal(err)
			}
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
					if response.Code != http.StatusOK {
						t.Errorf("close intent save: %d %s", response.Code, response.Body.String())
					}
					w.WriteHeader(http.StatusServiceUnavailable)
					return true
				}
			} else {
				count = 1
				f.provider.closeUnknown = true
			}
			_, err = issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, q)
			if err == nil || f.provider.closes != count {
				t.Fatalf("close cut: err=%v provider calls=%d", err, f.provider.closes)
			}
			ctx, _ := restartIssueResultServer(t, f)
			// A complete read may still return the former open version.
			f.provider.value.State, f.provider.value.StateVersion = "open", before.Remote.StateVersion
			observed := f.inspect(ctx, f.rootB)
			entries := observed.Records[result.Version].Decisions
			if len(entries) != 1 || entries[0].Status != "uncertain" || entries[0].UserReference != q.UserReference ||
				entries[0].StateVersion != before.Remote.StateVersion || entries[0].Decision != "yes" {
				t.Fatalf("lost or replaced consent: %+v", entries)
			}
			q.Token = observed.Token
			_, err = issue.DecideResult(ctx, f.provider, f.rootB, f.repo, 42, f.cardID, q)
			if err == nil || !strings.Contains(err.Error(), "uncertain") || f.provider.closes != count {
				t.Fatalf("retried an uncertain close: err=%v calls=%d", err, f.provider.closes)
			}
			expected := entries[0]
			if cut == "accepted-invisible" {
				f.provider.value.State, f.provider.value.StateVersion = "closed", "42:closed"
				expected.Status = "observed-closed"
			} else {
				// The user reopened the issue in a new state version independently.
				f.provider.value.StateVersion = "42:reopened"
				expected.Status = "superseded"
			}
			observed = f.inspect(ctx, f.rootB)
			entries = observed.Records[result.Version].Decisions
			if len(entries) != 1 || entries[0] != expected || f.provider.closes != count || f.provider.posts != 1 {
				t.Fatalf("incorrect settlement: %+v calls=%d", entries, f.provider.closes)
			}
		})
	}
}

func TestIssueResultCounterexamplesAndFixedSuffixes(t *testing.T) {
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
		if err != nil || rec.Status != "equivalent" || rec.CommentID != 1 || f.provider.posts != 0 {
			t.Fatalf("observed equivalent comment failed: rec=%+v err=%v posts=%d", rec, err, f.provider.posts)
		}
	})

	t.Run("evidence-change-requires-reassess-before-decide", func(t *testing.T) {
		f := newIssueResultFixture(t)
		view := f.inspect(f.ctxA, f.rootA)
		pub, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(view))
		if err != nil || f.provider.posts != 1 {
			t.Fatalf("initial publish: %+v %v", pub, err)
		}
		// Change the completed card's spec (digest changes without changing delivery commits).
		card, err := f.a.Project.Show(t.Context(), f.cardID)
		if err != nil {
			t.Fatal(err)
		}
		updated := card.Text + "\nExtra verified note for reassessment.\n"
		if _, err := f.a.Project.PutDocument(t.Context(), "update-done-summary", f.cardID, api.Document{
			Path: "spec.md", Text: updated, ExpectedRevision: card.Revision,
		}, nil); err != nil {
			t.Fatal(err)
		}
		afterChange := f.inspect(f.ctxA, f.rootA)
		if afterChange.Token == view.Token {
			t.Fatalf("expected observation token to change after editing spec.md: %s", afterChange.Token)
		}
		dec := issue.ResultDecision{Token: afterChange.Token, Version: pub.Version, Decision: "yes", UserReference: "close without reassess"}
		if _, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, dec); err == nil || f.provider.closes != 0 {
			t.Fatalf("stale-digest decide succeeded without reassess: err=%v closes=%d", err, f.provider.closes)
		}
		// Reassess binds the existing published record to the new digest without reposting.
		reassessed, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(afterChange))
		if err != nil || reassessed.Status != "published" || reassessed.Version != pub.Version || f.provider.posts != 1 {
			t.Fatalf("reassess failed: %+v %v posts=%d", reassessed, err, f.provider.posts)
		}
		afterReassess := f.inspect(f.ctxA, f.rootA)
		dec.Token = afterReassess.Token
		dec.UserReference = "close after reassess"
		closed, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, dec)
		if err != nil || f.provider.closes != 1 || len(closed.Decisions) != 1 || closed.Decisions[0].Status != "closed" {
			t.Fatalf("decide after reassess failed: %+v %v closes=%d", closed, err, f.provider.closes)
		}
	})
}

func TestIssueResultMissingLargeReportBlocksAndRestartReadsBothEnds(t *testing.T) {
	f := newIssueResultFixture(t)
	// Upgrade the completed card to large without report.md: service view must refuse admission.
	orig, err := f.a.Project.Show(t.Context(), f.cardID)
	if err != nil {
		t.Fatal(err)
	}
	largeSpec := strings.Replace(orig.Text, "- SIZE: small", "- SIZE: large", 1)
	if largeSpec == orig.Text {
		t.Fatal("fixture spec.md did not contain - SIZE: small")
	}
	updated, err := f.a.Project.PutDocument(t.Context(), "set-size-large", f.cardID, api.Document{
		Path: "spec.md", Text: largeSpec, ExpectedRevision: orig.Revision, ContractDecision: "test: upgrade done card to large",
	}, nil)
	if err != nil {
		t.Fatal(err)
	}
	query := api.IssueResultQuery{SourceKey: f.sourceKey, TaskID: f.cardID}
	if _, err := f.a.Project.IssueResult(t.Context(), query); err == nil {
		t.Fatal("service admitted a large done card without report.md")
	}
	// Provide the completion report, complete the issue result workflow, restart the server,
	// and read back board terminal state and central issue state separately.
	if _, err := f.a.Project.PutDocument(t.Context(), "add-report", f.cardID, api.Document{
		Path: "report.md", Text: "Implemented and verified\n", ExpectedRevision: updated.Revision,
	}, nil); err != nil {
		t.Fatal(err)
	}
	view := f.inspect(f.ctxA, f.rootA)
	pub, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(view))
	if err != nil || f.provider.posts != 1 {
		t.Fatalf("publish after report added: %+v %v", pub, err)
	}
	view = f.inspect(f.ctxA, f.rootA)
	if _, err := issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, issue.ResultDecision{
		Token: view.Token, Version: pub.Version, Decision: "yes", UserReference: "authorized close",
	}); err != nil || f.provider.closes != 1 {
		t.Fatalf("authorized close: %v closes=%d", err, f.provider.closes)
	}
	_, reopened := restartIssueResultServer(t, f)
	card, err := reopened.Project.Show(t.Context(), f.cardID)
	if err != nil || card.State != "done" || strings.TrimSpace(board.MetadataFrom(card.Text, board.FieldResult)) != "completed" {
		t.Fatalf("board read-back after restart: state=%s err=%v", card.State, err)
	}
	central, err := reopened.Project.IssueResult(t.Context(), query)
	if err != nil || central.Revision == 0 {
		t.Fatalf("central issue read-back after restart: rev=%d err=%v", central.Revision, err)
	}
	var store issue.ResultStore
	if err := json.Unmarshal(central.Store, &store); err != nil {
		t.Fatal(err)
	}
	rec := store.Records[pub.Version]
	if rec == nil || rec.Status != "published" || len(rec.Decisions) != 1 || rec.Decisions[0].Status != "closed" {
		t.Fatalf("restarted central record: %+v", rec)
	}
}

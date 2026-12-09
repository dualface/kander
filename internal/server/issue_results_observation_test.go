package server

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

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

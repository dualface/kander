package server

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"strings"
	"sync"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/issue"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

func TestIssueResultCASAcrossClientsPublishesOnlyOnce(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)
	inspection := f.inspect(f.ctxA, f.rootA)
	proposal := resultFixtureProposal(inspection)
	var arrivals atomic.Int32
	ready := make(chan struct{})
	f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/issues/results/save") {
			n := arrivals.Add(1)
			if n == 2 {
				close(ready)
			}
			if n <= 2 {
				select {
				case <-ready:
				case <-r.Context().Done():
					w.WriteHeader(http.StatusRequestTimeout)
					return true
				}
			}
		}
		return false
	}
	results := make([]issue.ResultRecord, 2)
	failures := make([]error, 2)
	var group sync.WaitGroup
	for i, ctx := range []context.Context{f.ctxA, f.ctxB} {
		group.Go(func() {
			results[i], failures[i] = issue.ApplyResult(ctx, f.provider, []string{f.rootA, f.rootB}[i], f.repo, 42, f.cardID, proposal)
		})
	}
	group.Wait()
	successes := 0
	for i, err := range failures {
		if err == nil {
			successes++
			testassert.Eq(t, results[i].Status, "published", "successful CAS did not publish")
		} else {
			expectCode(t, err, api.CodeRevisionConflict)
		}
	}
	testassert.False(t, successes != 1 || f.provider.posts != 1, "concurrent publications: success=%d posts=%d errors=%v", successes, f.provider.posts, failures)

	recovered := f.inspect(f.ctxB, f.rootB)
	testassert.Eq(t, len(recovered.Records), 1, "central records diverged: %+v", recovered.Records)

	for _, record := range recovered.Records {
		testassert.False(t, record.CommentID != 101 || record.Status != "published", "wrong formal result: %+v", record)
	}
}

func TestIssueResultUnknownExternalEffectsRecoverOnAnotherClient(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)
	inspection := f.inspect(f.ctxA, f.rootA)
	f.provider.postUnknown = true
	testassert.Err(t, testassert.ErrOf(issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(inspection))), "provider response was not lost")

	inspection = f.inspect(f.ctxB, f.rootB)
	var published issue.ResultRecord
	for _, record := range inspection.Records {
		published = *record
	}
	testassert.False(t, published.Status != "published" || published.CommentID != 101 || f.provider.posts != 1, "cross-client publication recovery: %+v", published)

	f.provider.closeUnknown = true
	decision := issue.ResultDecision{Token: inspection.Token, Version: published.Version, Decision: "yes", UserReference: "explicit separate user consent to close this exact issue state"}
	testassert.Err(t, testassert.ErrOf(issue.DecideResult(f.ctxB, f.provider, f.rootB, f.repo, 42, f.cardID, decision)), "close response was not lost")

	after := f.inspect(f.ctxA, f.rootA)
	record := after.Records[published.Version]
	testassert.False(t, record == nil || len(record.Decisions) != 1 || record.Decisions[0].Status != "observed-closed" || f.provider.closes != 1, "close recovery: %+v", record)
}

func TestIssueResultRejectsStaleResourceAndHistoryRegression(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)
	query := api.IssueResultQuery{SourceKey: f.sourceKey, TaskID: f.cardID}
	first, err := f.a.Project.IssueResult(t.Context(), query)
	testassert.NoErr(t, err)

	var work issue.ResultWork
	testassert.NoErr(t, json.Unmarshal(first.Work, &work))

	inspection := f.inspect(f.ctxA, f.rootA)
	input := api.IssueResultWrite{Query: query, ExpectedRevision: first.Revision, WorkDigest: work.Digest, Store: first.Store}
	expectCode(t, testassert.ErrOf(f.b.Project.SaveIssueResult(t.Context(), "stale-result-state", input)), api.CodeRevisionConflict)

	published, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(inspection))
	testassert.NoErr(t, err)

	current, err := f.b.Project.IssueResult(t.Context(), query)
	testassert.NoErr(t, err)

	var store issue.ResultStore
	testassert.NoErr(t, json.Unmarshal(current.Store, &store))

	delete(store.Records, published.Version)
	raw, err := json.Marshal(store)
	testassert.NoErr(t, err)

	input.ExpectedRevision, input.Store = current.Revision, raw
	testassert.Err(t, testassert.ErrOf(f.b.Project.SaveIssueResult(t.Context(), "delete-result-history", input)), "published result history removed")

	input.Store = current.Store
	input.WorkDigest = "changed-work"
	expectCode(t, testassert.ErrOf(f.b.Project.SaveIssueResult(t.Context(), "stale-result-evidence", input)), api.CodeRevisionConflict)
}

func TestIssueResultNewPendingSiblingFencesOldAssessment(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)
	inspection := f.inspect(f.ctxA, f.rootA)
	sibling, err := f.b.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "pending-issue-sibling", Title: "Complete remaining issue work", Language: "en"})
	testassert.NoErr(t, err)

	text := strings.Replace(sibling.Text, "## DISCUSSION\n", "## DISCUSSION\n\nSOURCE_ISSUE: "+f.sourceKey+" (anchor: "+f.cardID+")\n", 1)
	testassert.NoErr(t, testassert.ErrOf(f.b.Project.PutDocument(t.Context(), "bind-pending-sibling", sibling.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: sibling.Revision}, nil)))
	testassert.Err(t, testassert.ErrOf(issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(inspection))), "old assessment ignored new pending issue work")
	testassert.Eq(t, f.provider.posts, 0, "incomplete work set published a result")
}

func TestIssueResultAdoptsMigratedHistoryWithoutRepublishing(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t, true)
	query := api.IssueResultQuery{SourceKey: f.sourceKey, TaskID: f.cardID}
	state, err := f.a.Project.IssueResult(t.Context(), query)
	testassert.False(t, err != nil || state.Revision != 0, "legacy source was not read before central adoption: %+v %v", state, err)

	var original issue.ResultStore
	testassert.NoErr(t, json.Unmarshal(state.Store, &original))

	inspection := f.inspect(f.ctxB, f.rootB)
	record, err := issue.ApplyResult(f.ctxB, f.provider, f.rootB, f.repo, 42, f.cardID, resultFixtureProposal(inspection))
	testassert.NoErr(t, err)
	testassert.False(t, f.provider.posts != 1 || original.Records[record.Version] == nil || record.CommentID != 101, "legacy result was republished or lost: %+v", record)

	state, err = f.a.Project.IssueResult(t.Context(), query)
	testassert.False(t, err != nil || state.Revision == 0, "migrated history was not centrally adopted")

	var adopted issue.ResultStore
	testassert.NoErr(t, json.Unmarshal(state.Store, &adopted))
	testassert.Eq(t, adopted.Records[record.Version].Body, original.Records[record.Version].Body, "migration changed immutable comment body")
}

func TestIssueResultLaunchReceiptReplaysCompletedAndRetainsUncertain(t *testing.T) {
	for _, fail := range []bool{false, true} {
		t.Run(map[bool]string{false: "completed", true: "uncertain"}[fail], func(t *testing.T) {
			f := newIssueResultFixture(t)
			calls := 0
			var evidence string
			issue.SetTriageStarter(func(request issue.TriageLaunch) (issue.TriageOutcome, error) {
				calls++
				testassert.False(t, !request.ResultSync || request.Action == nil || request.CardSnapshot == nil || request.CardSnapshot.TaskID != f.cardID || request.ProjectDir == "", "result launch lacks private service facts")

				evidence = request.JSONPath
				testassert.NoErr(t, testassert.ErrOf(os.Stat(evidence)))

				if fail {
					return issue.TriageOutcome{}, errors.New("unknown terminal effect")
				}
				return issue.TriageOutcome{Address: "tmux:$1:@1:%1", Agent: "codex", Launcher: "tmux"}, nil
			})
			t.Cleanup(func() { issue.SetTriageStarter(nil) })
			options := issue.TriageOptions{CardID: f.cardID, Agent: "codex", Launcher: "tmux"}
			first, err := issue.StartResult(f.ctxA, f.provider, f.rootA, f.repo, 42, options)
			testassert.False(t, fail && err == nil || !fail && err != nil, "first launch: %+v %v", first, err)

			second, err := issue.StartResult(f.ctxA, f.provider, f.rootA, f.repo, 42, options)
			testassert.False(t, fail && err == nil || !fail && (err != nil || second.Address != first.Address), "launch replay: %+v %v", second, err)
			testassert.Eq(t, calls, 1, "unknown or completed launch was repeated")
			testassert.NoErr(t, testassert.ErrOf(os.Stat(evidence)), "recovery evidence removed")

			options.OperationID = "intentionally-new-session"
			_, _ = issue.StartResult(f.ctxA, f.provider, f.rootA, f.repo, 42, options)
			testassert.Eq(t, calls, 2, "explicit new operation did not obtain a distinct launch journal")
		})
	}
}

func restartIssueResultServer(t *testing.T, f *issueResultFixture) (context.Context, *remote.Session) {
	t.Helper()
	data := f.srv.data
	f.http.Close()
	testassert.NoErr(t, f.srv.Close())

	srv, err := Open(Options{DataDir: data})
	testassert.NoErr(t, err)

	f.srv = srv
	f.http = httptest.NewServer(srv.Handler())
	cl, err := client.New(f.http.URL, "result-b")
	testassert.NoErr(t, err)

	reopened := &remote.Session{Client: cl, Project: cl.Project(f.infoID), Info: f.b.Info, ServerURL: f.http.URL, Home: f.b.Home}
	return issue.WithRemoteResult(t.Context(), reopened, FastTempDir(t)), reopened
}

func TestIssueResultPublishedReceiptSurvivesResponseLossAndServerRestart(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)
	inspection := f.inspect(f.ctxA, f.rootA)
	var hide atomic.Bool
	hide.Store(true)
	f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if !hide.Load() || !strings.HasSuffix(r.URL.Path, "/issues/results/save") {
			return false
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return false
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		var input api.IssueResultWrite
		var store issue.ResultStore
		if json.Unmarshal(data, &input) != nil || json.Unmarshal(input.Store, &store) != nil {
			return false
		}
		published := false
		for _, record := range store.Records {
			published = published || record.Status == "published"
		}
		if !published {
			return false
		}
		response := httptest.NewRecorder()
		next.ServeHTTP(response, r)
		testassert.CheckEq(t, response.Code, http.StatusOK, "result before dropped response: %d %s", response.Code, response.Body.String())

		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}
	testassert.Err(t, testassert.ErrOf(issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(inspection))), "published result response was not lost")

	hide.Store(false)
	ctx, reopened := restartIssueResultServer(t, f)
	after := f.inspect(ctx, f.rootB)
	testassert.False(t, len(after.Records) != 1 || f.provider.posts != 1, "restart duplicated result publication")

	for _, record := range after.Records {
		testassert.False(t, record.Status != "published" || record.CommentID != 101, "lost result receipt: %+v", record)
	}
	raw, err := reopened.Project.IssueIndex(t.Context())
	testassert.NoErr(t, err)

	var index issue.Index
	testassert.NoErr(t, json.Unmarshal(raw, &index))
	testassert.False(t, index[f.sourceKey].ResultPending, "central result was ignored by issue index")
}

func TestIssueResultRefusalAndReopenRequireNewConsentAcrossClients(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)
	inspection := f.inspect(f.ctxA, f.rootA)
	record, err := issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(inspection))
	testassert.NoErr(t, err)

	inspection = f.inspect(f.ctxB, f.rootB)
	decision := issue.ResultDecision{Token: inspection.Token, Version: record.Version, Decision: "no", UserReference: "explicit refusal"}
	testassert.NoErr(t, testassert.ErrOf(issue.DecideResult(f.ctxB, f.provider, f.rootB, f.repo, 42, f.cardID, decision)))

	decision.Decision = "yes"
	testassert.Err(t, testassert.ErrOf(issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, decision)), "another client reused refusal as consent")

	decision.Reconsider = true
	decision.UserReference = "explicit user reconsideration"
	testassert.NoErr(t, testassert.ErrOf(issue.DecideResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, decision)))

	f.provider.mu.Lock()
	f.provider.value.State = "open"
	f.provider.value.StateVersion = "42:reopened"
	f.provider.mu.Unlock()
	testassert.Err(t, testassert.ErrOf(issue.DecideResult(f.ctxB, f.provider, f.rootB, f.repo, 42, f.cardID, decision)), "old consent survived reopen")
	testassert.Eq(t, f.provider.closes, 1, "reopened issue was closed using stale consent")
}

func TestIssueResultDefiniteRejectionAllowsFreshAssessmentAfterInspection(t *testing.T) {
	t.Parallel()
	f := newIssueResultFixture(t)
	inspection := f.inspect(f.ctxA, f.rootA)
	f.provider.postRejected = true
	testassert.Err(t, testassert.ErrOf(issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(inspection))), "definite provider refusal disappeared")

	f.provider.postRejected = false
	inspection = f.inspect(f.ctxB, f.rootB)
	for _, record := range inspection.Records {
		testassert.False(t, record.Status != "rejected" || len(record.Failures) != 1, "definite refusal history: %+v", record)
	}
	published, err := issue.ApplyResult(f.ctxB, f.provider, f.rootB, f.repo, 42, f.cardID, resultFixtureProposal(inspection))
	testassert.False(t, err != nil || published.Status != "published" || len(published.Failures) != 1 || f.provider.posts != 2 || len(f.provider.value.Comments) != 1, "fresh assessed retry: %+v %v posts=%d", published, err, f.provider.posts)
}

func TestIssueResultServerRejectsUnboundAssessmentBeforeProviderWrite(t *testing.T) {
	t.Parallel()
	for _, field := range []string{"digest", "evidence", "unreserved-publication"} {
		t.Run(field, func(t *testing.T) {
			f := newIssueResultFixture(t)
			inspection := f.inspect(f.ctxA, f.rootA)
			f.intercept = func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
				if !strings.HasSuffix(r.URL.Path, "/issues/results/save") {
					return false
				}
				data, err := io.ReadAll(r.Body)
				if err != nil {
					t.Error(err)
					return false
				}
				var input api.IssueResultWrite
				var store issue.ResultStore
				testassert.False(t, json.Unmarshal(data, &input) != nil || json.Unmarshal(input.Store, &store) != nil, "invalid intercepted result body")

				for _, record := range store.Records {
					if record.Status == "uncertain" {
						switch field {
						case "digest":
							record.CardDigest = "other-work"
						case "evidence":
							record.EvidenceVersion = "other-evidence"
						case "unreserved-publication":
							record.Status = "published"
							record.CommentID = 999
						}
					}
				}
				input.Store, err = json.Marshal(store)
				testassert.NoErr(t, err)

				data, err = json.Marshal(input)
				testassert.NoErr(t, err)

				r.Body = io.NopCloser(bytes.NewReader(data))
				r.ContentLength = int64(len(data))
				return false
			}
			expectCode(t, testassert.ErrOf(issue.ApplyResult(f.ctxA, f.provider, f.rootA, f.repo, 42, f.cardID, resultFixtureProposal(inspection))), api.CodeInvalidRequest)
			testassert.Eq(t, f.provider.posts, 0, "invalid assessment reached provider mutation")
		})
	}
}

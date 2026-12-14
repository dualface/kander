package remote_test

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"io"
	"net/http"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

// bumpPolicy writes the policy again unchanged, which moves its revision.
func bumpPolicy(t *testing.T, url string) {
	t.Helper()
	c, err := client.New(url, "policy-bumper")
	if err != nil {
		t.Error(err)
		return
	}
	info, err := c.Register(t.Context(), "golf", "")
	if err != nil {
		t.Error(err)
		return
	}
	p := c.Project(info.ID)
	current, err := p.Policy(t.Context())
	if err == nil {
		_, err = p.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: current.Values})
	}
	testassert.CheckNoErr(t, err)
}

// todoCard creates a ready card through the session.
func todoCard(t *testing.T, session *remote.Session, slug string) string {
	t.Helper()
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Claim " + slug, Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	task, err = session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	return task.TaskID
}

// A claim the server refuses as stale reads the policy again, with the cache,
// and is sent once more; a second stale refusal ends the command with the
// server's revision and kander policy show.
func TestClaimReadsAStalePolicyAgainAndRetriesOnce(t *testing.T) {
	var bumps, limit atomic.Int32
	var url string
	srv := startPolicyServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			// The policy changes between the command's read and its claim.
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/claim") && bumps.Load() < limit.Load() {
				bumps.Add(1)
				bumpPolicy(t, url)
			}
			next.ServeHTTP(w, r)
		})
	})
	url = srv.url()
	a := newServiceClient(t, url, nil)
	a.use(t)
	if code, _, errOut := runService(remote.NewPolicyCommand, "init", "--yes"); code != 0 {
		t.Fatalf("init: %d %s", code, errOut)
	}
	session := openSession(t)
	first, second := todoCard(t, session, "stale-once"), todoCard(t, session, "stale-twice")

	limit.Store(1)
	if code, _, errOut := runService(remote.NewMoveCommand, first, "working", "--owner", "claude"); code != 0 {
		t.Fatalf("claim after one stale refusal: %d %s", code, errOut)
	}
	shown, err := session.Project.Show(t.Context(), first)
	testassert.False(t, err != nil || shown.Claim == nil || shown.Claim.BranchSnapshot == nil || shown.Claim.BranchSnapshot.PolicyRevision != 2, "claim: %+v %v", shown.Claim, err)
	testassert.Eq(t, loadedConfig(t).Policy.Status().Revision, 2, "the refresh did not reach the cache: revision")

	limit.Store(bumps.Load() + 2)
	code, _, errOut := runService(remote.NewMoveCommand, second, "working", "--owner", "claude")
	testassert.False(t, code == 0 || !strings.Contains(errOut, "revision 4") || !strings.Contains(errOut, "kander policy show") || !strings.Contains(errOut, "changed again") || !strings.Contains(errOut, "the request was made with revision") || !strings.Contains(errOut, changedPrefix), "second stale refusal: %d %q", code, errOut)
	if shown, err := session.Project.Show(t.Context(), second); err != nil || shown.State != "todo" {
		t.Fatalf("card after two stale refusals: %+v %v", shown, err)
	}
}

// zeroClaimRevision rewrites the policy revision of every claim to 0 before
// the server reads it, so both attempts of the command are refused as stale
// although the client read the current revision. failPolicyAfter, when set,
// makes every policy read after the second claim fail.
func zeroClaimRevision(t *testing.T, failPolicyAfter bool) *policyServer {
	t.Helper()
	var claims atomic.Int32
	return startPolicyServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/claim") {
				body, err := io.ReadAll(r.Body)
				testassert.CheckNoErr(t, err)
				var fields map[string]any
				testassert.CheckNoErr(t, json.Unmarshal(body, &fields), "claim body")
				fields["policy_revision"] = 0
				body, err = json.Marshal(fields)
				testassert.CheckNoErr(t, err)
				r.Body = io.NopCloser(bytes.NewReader(body))
				r.ContentLength = int64(len(body))
				claims.Add(1)
			}
			if failPolicyAfter && r.Method == http.MethodGet && strings.HasSuffix(r.URL.Path, "/policy") && claims.Load() >= 2 {
				http.Error(w, "policy unavailable", http.StatusInternalServerError)
				return
			}
			next.ServeHTTP(w, r)
		})
	})
}

// changedPrefix is the generic English text of policy_revision_stale that the
// command output puts in front of a refusal of a policy that changed.
var changedPrefix = i18n.Text("en", "remote.error_policy_revision_stale")

// staleClaim inits the policy, then claims a card through a server that sees
// revision 0 on every claim, and returns the command's result.
func staleClaim(t *testing.T, srv *policyServer, jsonOutput bool) (int, string, string) {
	t.Helper()
	return staleClaimIn(t, srv, "", jsonOutput)
}

// staleClaimIn is staleClaim with the claim run as under --lang lang; an empty
// lang keeps the configured English.
func staleClaimIn(t *testing.T, srv *policyServer, lang string, jsonOutput bool) (int, string, string) {
	t.Helper()
	a := newServiceClient(t, srv.url(), nil)
	a.use(t)
	if code, _, errOut := runService(remote.NewPolicyCommand, "init", "--yes"); code != 0 {
		t.Fatalf("init: %d %s", code, errOut)
	}
	session := openSession(t)
	task := todoCard(t, session, "stale-not-carried")
	args := []string{task, "working", "--owner", "claude"}
	if jsonOutput {
		args = append([]string{"--json"}, args...)
	}
	if lang != "" {
		// The --lang override lives in the process, so it is undone for the next test.
		t.Setenv(config.EnvLang, lang)
		t.Setenv(config.EnvLangCLI, "1")
		config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
		t.Cleanup(func() { config.ApplyLanguageArgument([]string{"kander"}) })
	}
	code, out, errOut := runService(remote.NewMoveCommand, args...)
	shown, err := session.Project.Show(t.Context(), task)
	testassert.False(t, err != nil || shown.State != "todo", "card after two stale refusals: %+v %v", shown, err)
	return code, out, errOut
}

// A second stale refusal while the client read the server's current revision
// says that the request did not carry it, names both revisions and the
// server's answer with the revision the request carried, and does not tell
// the user to run the command again.
func TestSecondStaleRefusalWithTheCurrentRevisionNamesTheCarriedRevision(t *testing.T) {
	code, _, errOut := staleClaim(t, zeroClaimRevision(t, false), false)
	testassert.NotEq(t, code, 0, "claim succeeded: %q", errOut)
	for _, want := range []string{
		"this client read revision 1, which is the server's current revision 1",
		"the request was made with revision 0",
		"kander version",
		"server log",
	} {
		testassert.Contains(t, errOut, want, "message lacks")
	}
	testassert.False(t, strings.Contains(errOut, "changed again while") || strings.Contains(errOut, "kander policy show"), "message says the policy changed again: %q", errOut)
}

// The error code of the same-revision case stays policy_revision_stale.
func TestSecondStaleRefusalWithTheCurrentRevisionKeepsTheCode(t *testing.T) {
	code, out, errOut := staleClaim(t, zeroClaimRevision(t, false), true)
	testassert.NotEq(t, code, 0, "claim succeeded: %q %q", out, errOut)
	var result struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	err := json.Unmarshal([]byte(strings.TrimSpace(out+errOut)), &result)
	testassert.False(t, err != nil, "json output: %v %q %q", err, out, errOut)
	testassert.False(t, result.Error.Code != api.CodePolicyRevisionStale || !strings.Contains(result.Error.Message, "revision 0"), "error: %+v", result.Error)
	testassert.False(t, code != 1 || strings.Contains(result.Error.Message, changedPrefix), "exit %d, message with the changed prefix: %q", code, result.Error.Message)
}

// The same-revision refusal is shown without the generic text of the code,
// which says that the policy changed, in every interface language.
func TestSecondStaleRefusalWithTheCurrentRevisionHasNoChangedPrefix(t *testing.T) {
	for _, tc := range []struct{ lang, want string }{
		{"en", "The server refused this request as stale although this client read revision"},
		{"cn", "策略并没有再被修改"},
		{"ja", "ポリシーは変更されていません"},
	} {
		t.Run(tc.lang, func(t *testing.T) {
			code, _, errOut := staleClaimIn(t, zeroClaimRevision(t, false), tc.lang, false)
			testassert.False(t, code != 1 || !strings.Contains(errOut, tc.want), "exit %d, message lacks %q: %q", code, tc.want, errOut)
			prefix := i18n.Text(tc.lang, "remote.error_policy_revision_stale")
			testassert.False(t, strings.Contains(errOut, prefix), "message has the changed prefix %q: %q", prefix, errOut)
		})
	}
}

// When the server's revision cannot be read, the second stale refusal keeps
// the message of a policy that changed again and adds the server's answer.
func TestSecondStaleRefusalWithoutTheServerRevisionKeepsTheChangedMessage(t *testing.T) {
	code, _, errOut := staleClaim(t, zeroClaimRevision(t, true), false)
	testassert.NotEq(t, code, 0, "claim succeeded: %q", errOut)
	for _, want := range []string{"changed again", "server is at revision ?", "the request was made with revision 0", "kander policy show", changedPrefix} {
		testassert.Contains(t, errOut, want, "message lacks")
	}
}

func TestReclaimRetriesStalePolicyWithSameKey(t *testing.T) {
	type attempt struct {
		key string
		req api.ClaimRequest
	}
	calls := make(chan attempt, 3)
	var url string
	srv := startPolicyServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, "/reclaim") {
				next.ServeHTTP(w, r)
				return
			}
			var req api.ClaimRequest
			testassert.CheckNoErr(t, json.NewDecoder(r.Body).Decode(&req))
			calls <- attempt{r.Header.Get(api.HeaderIdempotencyKey), req}
			code := api.CodeInvalidRequest
			if len(calls) == 1 {
				bumpPolicy(t, url)
				code = api.CodePolicyRevisionStale
			}
			w.Header().Set(api.HeaderProtocol, strconv.Itoa(api.ProtocolVersion))
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_ = json.NewEncoder(w).Encode(api.Error{Code: code, Message: "test refusal"})
		})
	})
	url = srv.url()
	a := newServiceClient(t, url, nil)
	a.use(t)
	if code, _, out := runService(remote.NewPolicyCommand, "init", "--yes"); code != 0 {
		t.Fatal(out)
	}
	id := todoCard(t, openSession(t), "retry-reclaim")
	code, _, out := runService(remote.NewMoveCommand, id, "working", "--owner", "codex", "--decision", "test")
	testassert.False(t, code == 0 || len(calls) != 2, "got %d calls, code %d, %s", len(calls), code, out)
	first, second := <-calls, <-calls
	testassert.False(t, first.key == "" || first.key != second.key || first.req.PolicyRevision != 1 || second.req.PolicyRevision != 2 || first.req.ExecutionID != second.req.ExecutionID, "unexpected retries: %+v %+v", first, second)
}

// legacyServerTransport answers the creation of a note or wrap-up request the
// way a server that predates both kinds does: with its one combined message.
type legacyServerTransport struct {
	next   http.RoundTripper
	legacy *atomic.Bool
	sent   *atomic.Int32
}

func (l legacyServerTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if l.legacy.Load() && r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/requests") {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			return nil, err
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		var input api.NewCollabRequest
		if json.Unmarshal(body, &input) == nil && (input.Kind == api.RequestNote || input.Kind == api.RequestWrapUp) {
			l.sent.Add(1)
			refusal, _ := json.Marshal(api.Error{Code: api.CodeInvalidRequest, Message: "request needs kind, client and a message of at most 64 KiB"})
			header := http.Header{"Content-Type": {"application/json"}, api.HeaderProtocol: {strconv.Itoa(api.ProtocolVersion)}}
			return &http.Response{StatusCode: http.StatusBadRequest, Header: header, Body: io.NopCloser(bytes.NewReader(refusal)), Request: r}, nil
		}
	}
	return l.next.RoundTrip(r)
}

func useLegacyServer(t *testing.T) (legacy *atomic.Bool, sent *atomic.Int32) {
	t.Helper()
	legacy, sent = &atomic.Bool{}, &atomic.Int32{}
	legacy.Store(true)
	saved := http.DefaultTransport
	http.DefaultTransport = legacyServerTransport{next: saved, legacy: legacy, sent: sent}
	t.Cleanup(func() { http.DefaultTransport = saved })
	return legacy, sent
}

// A server that predates the note kind refuses it; the client names the kind
// and asks for the upgrade, and the same message goes through once the server
// is upgraded.
func TestOldServerRefusesNoteAndWrapUpWithAnUpgradeMessage(t *testing.T) {
	f := newRequestReceiptFixture(t, false)
	legacy, sent := useLegacyServer(t)
	task := f.grant.Task.TaskID
	for _, kind := range []string{api.RequestNote, api.RequestWrapUp} {
		input := api.NewCollabRequest{Kind: kind, Message: "Hello " + kind, TargetGeneration: 1}
		_, err := f.sender.SendRequest(t.Context(), "key-"+kind, task, input, "logical-"+kind)
		testassert.False(t, !api.IsCode(err, api.CodeInvalidRequest) || !strings.Contains(err.Error(), config.Text("remote.request_kind_server_upgrade", kind)), "%s on the old server: %v", kind, err)
	}
	testassert.Eq(t, sent.Load(), 2, "the old server saw")

	legacy.Store(false)
	// The failed attempt left no pending receipt, so the same command runs again.
	input := api.NewCollabRequest{Kind: api.RequestNote, Message: "Hello note", TargetGeneration: 1}
	got, err := f.sender.SendRequest(t.Context(), "retry-note", task, input, "logical-note")
	testassert.False(t, err != nil || got.Kind != api.RequestNote || got.Status != api.RequestOpen, "note after the upgrade: %+v %v", got, err)
	requests, err := f.holder.Requests(t.Context(), task)
	testassert.False(t, err != nil || len(requests) != 1 || requests[0].Kind != api.RequestNote, "requests after the upgrade: %+v %v", requests, err)
}

// Only the legacy combined message of the two new kinds is turned into the
// upgrade message; every other failure stays as it is.
func TestRequestCreateErrorOnlyRewritesTheLegacyRejection(t *testing.T) {
	legacy := &api.Error{Code: api.CodeInvalidRequest, Message: "request needs kind, client and a message of at most 64 KiB", Status: 400}
	for _, kind := range []string{api.RequestNote, api.RequestWrapUp} {
		got := remote.RequestCreateError(kind, legacy)
		testassert.CheckFalse(t, !api.IsCode(got, api.CodeInvalidRequest) || got == error(legacy) || !strings.Contains(got.Error(), kind), "%s: legacy rejection became %v", kind, got)
	}
	testassert.CheckEq(t, remote.RequestCreateError(api.RequestSync, legacy), error(legacy), "sync")
	other := &api.Error{Code: api.CodeInvalidRequest, Message: "a note request carries no dispatch"}
	testassert.CheckEq(t, remote.RequestCreateError(api.RequestNote, other), error(other), "new server refusal was rewritten")
	testassert.CheckNoErr(t, remote.RequestCreateError(api.RequestNote, nil), "nil became")
	for _, lang := range []string{"en", "ja", "cn"} {
		for _, id := range []string{"remote.request_kind_server_upgrade", "remote.request_message_empty", "remote.request_message_too_long"} {
			text := i18n.Text(lang, id, "note")
			testassert.CheckFalse(t, text == "" || text == id || !i18n.Has(id), "%s: no text for %s", lang, id)
		}
		testassert.CheckContains(t, i18n.Text(lang, "remote.request_kind_server_upgrade", "note"), "note", "%s: the upgrade text does not name the kind", lang)
	}
}

func TestCheckRequestMessage(t *testing.T) {
	for _, message := range []string{"", " ", "\t\n  "} {
		testassert.CheckErr(t, remote.CheckRequestMessage(message), "blank message %q accepted", message)
	}
	testassert.CheckNoErr(t, remote.CheckRequestMessage(strings.Repeat("a", api.MaxRequestMessage)), "a message at the bound")
	testassert.CheckErr(t, remote.CheckRequestMessage(strings.Repeat("a", api.MaxRequestMessage+1)), "a message over the bound was accepted")
	testassert.
		// The bound counts bytes, not characters.
		CheckErr(t, remote.CheckRequestMessage(strings.Repeat("é", api.MaxRequestMessage/2+1)), "a multi-byte message over the bound was accepted")
}

// An unresolved receipt that an older client saved for a plain notification
// has kind sync; the new client reconciles it against the stored request and
// never recomputes the kind.
func TestPendingReceiptOfAnOlderClientStillReconciles(t *testing.T) {
	f := newRequestReceiptFixture(t, true)
	input := api.NewCollabRequest{Kind: api.RequestSync, Message: "Plain notification from an older client", TargetGeneration: 1}
	testassert.Err(t, testassert.ErrOf(f.sender.SendRequest(t.Context(), "older-operation", f.grant.Task.TaskID, input, "older-logical")), "outage was not surfaced")
	f.blockFacts.Store(false)
	result, found, err := f.sender.RecoverRequest(t.Context(), "older-logical")
	testassert.False(t, err != nil || !found || result.Kind != api.RequestSync || result.ID != api.CollaborationRequestID("older-operation"), "older receipt: %+v %v %v", result, found, err)
}

const (
	aggregateBatch  = "aggregate-batch"
	aggregateBase   = "1111111111111111111111111111111111111111"
	aggregateTarget = "2222222222222222222222222222222222222222"
	aggregateFix    = "3333333333333333333333333333333333333333"
)

// aggregateFixture is a planned two-holder batch: every aggregation is a joint
// publication, holder a runs the commands and holder b confirms.
type aggregateFixture struct {
	t    *testing.T
	a, b *remote.Session
	ids  []string
}

func newAggregateFixture(t *testing.T) *aggregateFixture {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	a, b, ids := publicationSessions(t)
	f := &aggregateFixture{t: t, a: a, b: b, ids: ids}
	plan := board.ReviewPlan{Schema: 1, PlanID: "aggregate-plan", Sealed: true, Author: "coordinator", Basis: "verify aggregate replay", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: ids, Batches: []board.ReviewPlanBatch{{BatchID: aggregateBatch, TaskIDs: ids, Base: aggregateBase, TargetCommit: aggregateTarget, Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository policy"}}}}
	proof := f.joint("review-plan", plan)
	testassert.NoErr(t, testassert.ErrOf(a.Project.ReviewPlan(t.Context(), client.NewKey(), plan, proof)))
	return f
}

// joint runs a joint authority to completion through b's confirmation.
func (f *aggregateFixture) joint(operation string, payload any) *client.Claim {
	f.t.Helper()
	_, err := f.a.ReviewAuthority(f.t.Context(), operation, payload, f.ids)
	testassert.NoErr(f.t, testassert.ErrOf(f.b.ConfirmReviewPublication(f.t.Context(), pendingPublicationID(f.t, err), f.ids[1])))
	proof, err := f.a.ReviewAuthority(f.t.Context(), operation, payload, f.ids)
	testassert.NoErr(f.t, err)
	return proof
}

// aggregate runs AggregateReview to completion and returns its answer with the
// publication ID it asked b to confirm.
func (f *aggregateFixture) aggregate() (json.RawMessage, string) {
	f.t.Helper()
	_, err := f.a.AggregateReview(f.t.Context(), aggregateBatch)
	id := pendingPublicationID(f.t, err)
	testassert.NoErr(f.t, testassert.ErrOf(f.b.ConfirmReviewPublication(f.t.Context(), id, f.ids[1])))
	out, err := f.a.AggregateReview(f.t.Context(), aggregateBatch)
	testassert.NoErr(f.t, err)
	return out, id
}

func (f *aggregateFixture) view() board.ReviewBatchView {
	f.t.Helper()
	raw, err := f.a.Project.ReviewBatchView(f.t.Context(), aggregateBatch)
	testassert.NoErr(f.t, err)
	var v board.ReviewBatchView
	testassert.NoErr(f.t, json.Unmarshal(raw, &v))
	return v
}

func (f *aggregateFixture) advance() {
	f.t.Helper()
	x := board.ReviewBatchAdvance{BatchID: aggregateBatch, ExpectedRevision: f.view().Batch.Revision, Advance: board.ReviewAdvance{PreviousTarget: aggregateTarget, Target: aggregateFix, Reason: "fixture fix", Deliveries: map[string]string{aggregateFix: f.ids[0]}}}
	proof := f.joint("review-advance", x)
	testassert.NoErr(f.t, testassert.ErrOf(f.a.Project.ReviewAction(f.t.Context(), client.NewKey(), "advance", x, proof)))
}

func (f *aggregateFixture) requests() int {
	f.t.Helper()
	requests, err := f.a.Project.Requests(f.t.Context(), f.ids[1])
	testassert.NoErr(f.t, err)
	return len(requests)
}

// digest is the view hash a close request binds for the printed answer.
func digest(t *testing.T, out json.RawMessage) string {
	t.Helper()
	v := testkit.UnmarshalJSON[board.ReviewBatchView](t, out)
	return board.ReviewViewDigest(v)
}

func TestAggregateAfterViewChangePublishesCurrentViewAndCloses(t *testing.T) {
	f := newAggregateFixture(t)
	first, firstID := f.aggregate()
	testassert.Eq(t, digest(t, first), board.ReviewViewDigest(f.view()), "first aggregation is not the current view")

	before := f.requests()
	again, err := f.a.AggregateReview(t.Context(), aggregateBatch)
	testassert.
		// The server answers a fresh publication indented and a replay compact;
		// the command prints both through the view type, so the hash decides.
		False(t, err != nil || digest(t, again) != digest(t, first) || f.requests() != before, "unchanged view did not replay the publication: %v", err)

	f.advance()
	before = f.requests()
	_, err = f.a.AggregateReview(t.Context(), aggregateBatch)
	testassert.NotEq(t, pendingPublicationID(t, err), firstID, "changed view reused publication")
	testassert.False(t, f.requests() <= before, "changed view sent no confirmation request")
	second, _ := f.aggregate()
	current := f.view()
	testassert.False(t, digest(t, second) != board.ReviewViewDigest(current) || current.Batch.TargetCommit != aggregateFix, "aggregation after the advance is stale: %s", second)

	request := board.ReviewCloseRequest{BatchID: aggregateBatch, ExpectedRevision: current.Batch.Revision, ViewHash: digest(t, second), Author: "coordinator", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(current, request)
	testassert.NoErr(t, err)
	evidence := board.ReviewGitEvidence{CWD: "/host-a/clone", Head: aggregateFix, VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	body := map[string]any{"request": request, "evidence": evidence}
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.ReviewClose(t.Context(), client.NewKey(), body, f.joint("review-close:"+aggregateBatch, body))), "close bound to the new aggregation failed")
}

func TestAggregateIgnoresReplayRecordOfOlderClient(t *testing.T) {
	f := newAggregateFixture(t)
	// An older client keyed the aggregation by the batch ID alone.
	operation := "review-aggregate:" + aggregateBatch
	proof := f.joint(operation, aggregateBatch)
	testassert.NoErr(t, testassert.ErrOf(f.a.Project.ReviewAggregate(t.Context(), client.NewKey(), aggregateBatch, proof)))
	f.advance()
	out, id := f.aggregate()
	testassert.False(t, id == proof.PublicationID || digest(t, out) != board.ReviewViewDigest(f.view()), "older replay record returned a stale view: %s", out)
}

func TestAggregateRefusesReplayedResultOfAnotherView(t *testing.T) {
	f := newAggregateFixture(t)
	_, firstID := f.aggregate()
	f.advance()
	// Point the record of the current view at the earlier publication.
	root, err := f.a.LocalDataRoot()
	testassert.NoErr(t, err)
	key, err := json.Marshal(struct {
		Operation string
		Material  json.RawMessage
	}{"review-aggregate:" + aggregateBatch + "@view:" + board.ReviewViewDigest(f.view()), json.RawMessage(`"` + aggregateBatch + `"`)})
	testassert.NoErr(t, err)
	sum := sha256.Sum256(key)
	record := filepath.Join(root, "review-operations", hex.EncodeToString(sum[:])+".json")
	testassert.NoErr(t, os.WriteFile(record, []byte(`["`+firstID+`"]`), 0o600))
	out, err := f.a.AggregateReview(t.Context(), aggregateBatch)
	testassert.False(t, err == nil || out != nil || !strings.Contains(err.Error(), aggregateBatch), "stale replay was accepted: %s %v", out, err)
}

// publishedPrepare answers every preparation as already published and returns
// a saved aggregation, as a server would for a reused publication ID.
type publishedPrepare struct {
	remote.ProjectService
	saved json.RawMessage
}

func (p publishedPrepare) PreparePublication(_ context.Context, request api.PublicationPrepare) (api.Publication, error) {
	return api.Publication{PublicationPrepare: request, Status: "published", Result: p.saved}, nil
}

func (p publishedPrepare) ReviewAggregate(context.Context, string, string, *client.Claim) (json.RawMessage, error) {
	return p.saved, nil
}

func TestAggregateRefusesPublishedPreparationOfAnotherView(t *testing.T) {
	f := newAggregateFixture(t)
	first, _ := f.aggregate()
	f.advance()
	stubbed := *f.a
	stubbed.Project = publishedPrepare{ProjectService: f.a.Project, saved: first}
	out, err := stubbed.AggregateReview(t.Context(), aggregateBatch)
	testassert.False(t, err == nil || out != nil || !strings.Contains(err.Error(), aggregateBatch), "stale published preparation was accepted: %s %v", out, err)
}

// mainWorktreeOf returns the main worktree of the repository of dir as Git
// prints it; Git resolves symbolic links such as macOS's /var.
func mainWorktreeOf(t *testing.T, dir string) string {
	t.Helper()
	listing := deliveryGit(t, dir, "worktree", "list", "--porcelain")
	first, _, _ := strings.Cut(listing, "\n")
	return strings.TrimPrefix(first, "worktree ")
}

// infoExclude is the repository-local exclude file of the checkout at dir.
func infoExclude(t *testing.T, dir string) string {
	t.Helper()
	return deliveryGit(t, dir, "rev-parse", "--path-format=absolute", "--git-path", "info/exclude")
}

// intentFile is the intent record of the first generation of task.
func (f *integrationFixture) intentFile(task api.Task) string {
	f.t.Helper()
	root, err := f.a.LocalDataRoot()
	testassert.NoErr(f.t, err)
	return filepath.Join(root, "worktree-intents", task.TaskID, "g1.json")
}

// refusedWithoutTrace checks that a refused preparation left no intent, no
// task directory, no task branch and no registered worktree.
func (f *integrationFixture) refusedWithoutTrace(task api.Task, main string) {
	f.t.Helper()
	testassert.True(f.t, os.IsNotExist(testassert.ErrOf(os.Lstat(f.intentFile(task)))), "a refusal writes no intent")
	if info, err := os.Lstat(filepath.Join(main, "worktrees", task.TaskID)); err == nil && info.IsDir() {
		f.t.Fatal("a refusal creates no task directory")
	}
	branch := api.ExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation)
	testassert.Eq(f.t, deliveryGit(f.t, f.first, "for-each-ref", "--format=%(refname)", "refs/heads/"+branch), "", "a refusal creates no task branch")
	testassert.NotContains(f.t, deliveryGit(f.t, f.first, "worktree", "list", "--porcelain"), task.TaskID, "a refusal registers no worktree")
}

// A new generation's worktree lives below the project main worktree, the main
// worktree's status does not show it, and the intent stays in the client's
// private directory.
func TestPrepareWorktreeCreatesTheWorktreeBelowTheProjectMainWorktree(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	main := mainWorktreeOf(t, f.first)
	exclude := infoExclude(t, f.first)
	testassert.NoErr(t, os.RemoveAll(filepath.Dir(exclude)))
	worktree, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	testassert.NoErr(t, err)
	want := filepath.Join(main, "worktrees", task.TaskID, "g1")
	testassert.Eq(t, worktree.Path, want, "worktree")
	if data, err := os.ReadFile(exclude); err != nil || string(data) != "/worktrees/\n" {
		t.Fatalf("a missing info/exclude is created with the worktrees line: %q %v", data, err)
	}
	testassert.NotContains(t, deliveryGit(t, f.first, "status", "--porcelain", "--untracked-files=all"), "worktrees", "the main worktree's status shows the task worktree")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(filepath.Join(main, ".gitignore")))), ".gitignore must not be written")
	data, err := os.ReadFile(f.intentFile(task))
	testassert.NoErr(t, err)
	var intent remote.ExecutionWorktree
	if err := json.Unmarshal(data, &intent); err != nil || intent.Path != want {
		t.Fatalf("the intent in the client directory records %q: %+v %v", want, intent, err)
	}
	again, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
	testassert.False(t, err != nil || again.Path != want, "a retry keeps the recorded worktree: %+v %v", again, err)
}

// A start from a linked worktree, such as an orchestrator's group worktree,
// still puts the task worktree below the project main worktree.
func TestPrepareWorktreeFromALinkedWorktreeUsesTheMainWorktree(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	main := mainWorktreeOf(t, f.first)
	linked := filepath.Join(main, "worktrees", "20261101-sample-group")
	deliveryGit(t, f.first, "worktree", "add", "-b", "group/20261101-sample-group", linked, f.base)
	worktree, err := f.a.PrepareWorktree(t.Context(), linked, f.base, f.credential)
	testassert.NoErr(t, err)
	want := filepath.Join(main, "worktrees", task.TaskID, "g1")
	testassert.False(t, worktree.Path != want, "worktree = %q, want %q", worktree.Path, want)
}

// Rules that already ignore the worktrees directory leave info/exclude and
// .gitignore byte for byte as they were.
func TestPrepareWorktreeLeavesExistingIgnoreRulesAlone(t *testing.T) {
	for name, place := range map[string]string{"gitignore": ".gitignore", "exclude": ""} {
		t.Run(name, func(t *testing.T) {
			isolateGlobalGit(t)
			f := newIntegrationGitFixture(t)
			f.publishedBaseline()
			main := mainWorktreeOf(t, f.first)
			exclude := infoExclude(t, f.first)
			gitignore := filepath.Join(main, ".gitignore")
			testassert.NoErr(t, os.WriteFile(gitignore, []byte("*.log\n"), 0o600))
			target := exclude
			if place != "" {
				target = filepath.Join(main, place)
			}
			testassert.NoErr(t, os.WriteFile(target, []byte("*.log\n/worktrees/\n"), 0o600))
			before := map[string][]byte{}
			for _, path := range []string{exclude, gitignore} {
				before[path], _ = os.ReadFile(path)
			}
			testassert.NoErr(t, testassert.ErrOf(f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)))
			for path, data := range before {
				after, _ := os.ReadFile(path)
				testassert.False(t, string(after) != string(data), "%s changed: %q -> %q", path, data, after)
			}
		})
	}
}

// A .gitignore rule that re-includes the worktrees directory defeats the
// exclude line; the preparation stops before it records or creates anything.
func TestPrepareWorktreeRefusesWhenGitignoreReincludesTheWorktrees(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	main := mainWorktreeOf(t, f.first)
	testassert.NoErr(t, os.WriteFile(filepath.Join(main, ".gitignore"), []byte("!/worktrees/\n"), 0o600))
	testassert.ErrContains(t, testassert.ErrOf(f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)), config.Text("remote.worktrees_not_ignored", filepath.Join(main, "worktrees"), infoExclude(t, f.first)))
	f.refusedWithoutTrace(task, main)
}

// A symbolic link at the worktrees directory or at the task directory is
// refused before anything is written.
func TestPrepareWorktreeRefusesALinkOnTheWay(t *testing.T) {
	for _, level := range []string{"worktrees", "task"} {
		t.Run(level, func(t *testing.T) {
			isolateGlobalGit(t)
			f := newIntegrationGitFixture(t)
			task := f.publishedBaseline()
			main := mainWorktreeOf(t, f.first)
			link := filepath.Join(main, "worktrees")
			if level == "task" {
				testassert.NoErr(t, os.Mkdir(link, 0o755))
				link = filepath.Join(link, task.TaskID)
			}
			outside := t.TempDir()
			makeDirectoryLink(t, link, outside)
			exclude := infoExclude(t, f.first)
			before, _ := os.ReadFile(exclude)
			_, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
			testassert.ErrContains(t, err, link)
			after, _ := os.ReadFile(exclude)
			testassert.False(t, string(after) != string(before), "a refusal leaves info/exclude alone: %q -> %q", before, after)
			entries, err := os.ReadDir(outside)
			testassert.False(t, err != nil || len(entries) != 0, "nothing is created through the link: %v %v", entries, err)
			f.refusedWithoutTrace(task, main)
		})
	}
}

// An intent of an earlier release names the client-private location; its
// retry keeps that location. An intent naming any other place stops.
func TestPrepareWorktreeRetryKeepsTheLocationItsIntentRecorded(t *testing.T) {
	t.Run("client-private location", func(t *testing.T) {
		isolateGlobalGit(t)
		f := newIntegrationGitFixture(t)
		task := f.publishedBaseline()
		f.recordWorktreeIntent(task, api.ExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation))
		root, err := f.a.LocalDataRoot()
		testassert.NoErr(t, err)
		worktree, err := f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)
		testassert.NoErr(t, err)
		want := filepath.Join(root, "worktrees", task.TaskID, "g1")
		testassert.False(t, worktree.Path != want, "worktree = %q, want the recorded %q", worktree.Path, want)
	})
	t.Run("another place", func(t *testing.T) {
		isolateGlobalGit(t)
		f := newIntegrationGitFixture(t)
		task := f.publishedBaseline()
		intent := remote.ExecutionWorktree{Path: filepath.Join(t.TempDir(), "worktrees", task.TaskID, "g1"), Branch: api.ExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation), Base: f.base, ExecutionID: f.credential.ExecutionID, Generation: f.credential.Generation, Phase: "creating"}
		data, _ := json.Marshal(intent)
		path := f.intentFile(task)
		testassert.NoErr(t, os.MkdirAll(filepath.Dir(path), 0o700))
		testassert.NoErr(t, os.WriteFile(path, data, 0o600))
		testassert.ErrContains(t, testassert.ErrOf(f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)), config.Text("remote.worktree_recovery_required"))
	})
}

// A bare repository has no main worktree: the preparation refuses before it
// fetches, records or creates anything.
func TestPrepareWorktreeRefusesABareRepository(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	bare := filepath.Join(f.root, "work.git")
	deliveryGit(t, f.root, "clone", "--bare", f.bare, bare)
	linked := filepath.Join(f.root, "bare-checkout")
	deliveryGit(t, bare, "worktree", "add", linked, "v2")
	_, err := f.a.PrepareWorktree(t.Context(), linked, f.base, f.credential)
	var missing *remote.MainWorktreeMissingError
	testassert.False(t, !errors.As(err, &missing) || filepath.Base(missing.Repository) != "work.git", "err = %v, want a missing main worktree naming the bare repository", err)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(f.intentFile(task)))), "a refusal writes no intent")
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(filepath.Join(bare, "worktrees", task.TaskID)))), "nothing is created in Git's own worktrees directory")
}

func TestPrepareWorktreeRefusesAnUnknownIntentPhase(t *testing.T) {
	isolateGlobalGit(t)
	f := newIntegrationGitFixture(t)
	task := f.publishedBaseline()
	branch := api.ExecutionBranch(f.a.Info.ID, task.TaskID, f.credential.Generation)
	f.recordWorktreeIntent(task, branch)
	path := f.intentFile(task)
	data, err := os.ReadFile(path)
	testassert.NoErr(t, err)
	intent := testkit.UnmarshalJSON[remote.ExecutionWorktree](t, data)
	intent.Phase = "unknown"
	data, err = json.Marshal(intent)
	testassert.NoErr(t, err)
	testassert.NoErr(t, os.WriteFile(path, data, 0o600))
	testassert.Err(t, testassert.ErrOf(f.a.PrepareWorktree(t.Context(), f.first, f.base, f.credential)), "accepted an unknown worktree phase")
	after, err := os.ReadFile(path)
	testassert.False(t, err != nil || string(after) != string(data), "intent changed on refusal: %q %v", after, err)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(intent.Path))), "worktree created on refusal")
}

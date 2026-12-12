package remote_test

import (
	"bytes"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/i18n"
	"github.com/dualface/kander/v2/internal/remote"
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
	if err != nil {
		t.Error(err)
	}
}

// todoCard creates a ready card through the session.
func todoCard(t *testing.T, session *remote.Session, slug string) string {
	t.Helper()
	task, err := session.Project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Claim " + slug, Language: "en"})
	if err != nil {
		t.Fatal(err)
	}
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if task, err = session.Project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
		t.Fatal(err)
	}
	if _, err = session.Project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
		t.Fatal(err)
	}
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
	if err != nil || shown.Claim == nil || shown.Claim.BranchSnapshot == nil || shown.Claim.BranchSnapshot.PolicyRevision != 2 {
		t.Fatalf("claim: %+v %v", shown.Claim, err)
	}
	if revision := loadedConfig(t).Policy.Status().Revision; revision != 2 {
		t.Fatalf("the refresh did not reach the cache: revision %d", revision)
	}

	limit.Store(bumps.Load() + 2)
	code, _, errOut := runService(remote.NewMoveCommand, second, "working", "--owner", "claude")
	if code == 0 || !strings.Contains(errOut, "revision 4") || !strings.Contains(errOut, "kander policy show") ||
		!strings.Contains(errOut, "changed again") || !strings.Contains(errOut, "the request was made with revision") ||
		!strings.Contains(errOut, changedPrefix) {
		t.Fatalf("second stale refusal: %d %q", code, errOut)
	}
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
				if err != nil {
					t.Error(err)
				}
				var fields map[string]any
				if err := json.Unmarshal(body, &fields); err != nil {
					t.Errorf("claim body: %v", err)
				}
				fields["policy_revision"] = 0
				if body, err = json.Marshal(fields); err != nil {
					t.Error(err)
				}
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
	if shown, err := session.Project.Show(t.Context(), task); err != nil || shown.State != "todo" {
		t.Fatalf("card after two stale refusals: %+v %v", shown, err)
	}
	return code, out, errOut
}

// A second stale refusal while the client read the server's current revision
// says that the request did not carry it, names both revisions and the
// server's answer with the revision the request carried, and does not tell
// the user to run the command again.
func TestSecondStaleRefusalWithTheCurrentRevisionNamesTheCarriedRevision(t *testing.T) {
	code, _, errOut := staleClaim(t, zeroClaimRevision(t, false), false)
	if code == 0 {
		t.Fatalf("claim succeeded: %q", errOut)
	}
	for _, want := range []string{
		"this client read revision 1, which is the server's current revision 1",
		"the request was made with revision 0",
		"kander version",
		"server log",
	} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("message lacks %q: %q", want, errOut)
		}
	}
	if strings.Contains(errOut, "changed again while") || strings.Contains(errOut, "kander policy show") {
		t.Fatalf("message says the policy changed again: %q", errOut)
	}
}

// The error code of the same-revision case stays policy_revision_stale.
func TestSecondStaleRefusalWithTheCurrentRevisionKeepsTheCode(t *testing.T) {
	code, out, errOut := staleClaim(t, zeroClaimRevision(t, false), true)
	if code == 0 {
		t.Fatalf("claim succeeded: %q %q", out, errOut)
	}
	var result struct {
		Error struct {
			Code    string `json:"code"`
			Message string `json:"message"`
		} `json:"error"`
	}
	if err := json.Unmarshal([]byte(strings.TrimSpace(out+errOut)), &result); err != nil {
		t.Fatalf("json output: %v %q %q", err, out, errOut)
	}
	if result.Error.Code != api.CodePolicyRevisionStale || !strings.Contains(result.Error.Message, "revision 0") {
		t.Fatalf("error: %+v", result.Error)
	}
	if code != 1 || strings.Contains(result.Error.Message, changedPrefix) {
		t.Fatalf("exit %d, message with the changed prefix: %q", code, result.Error.Message)
	}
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
			if code != 1 || !strings.Contains(errOut, tc.want) {
				t.Fatalf("exit %d, message lacks %q: %q", code, tc.want, errOut)
			}
			if prefix := i18n.Text(tc.lang, "remote.error_policy_revision_stale"); strings.Contains(errOut, prefix) {
				t.Fatalf("message has the changed prefix %q: %q", prefix, errOut)
			}
		})
	}
}

// When the server's revision cannot be read, the second stale refusal keeps
// the message of a policy that changed again and adds the server's answer.
func TestSecondStaleRefusalWithoutTheServerRevisionKeepsTheChangedMessage(t *testing.T) {
	code, _, errOut := staleClaim(t, zeroClaimRevision(t, true), false)
	if code == 0 {
		t.Fatalf("claim succeeded: %q", errOut)
	}
	for _, want := range []string{"changed again", "server is at revision ?", "the request was made with revision 0", "kander policy show", changedPrefix} {
		if !strings.Contains(errOut, want) {
			t.Fatalf("message lacks %q: %q", want, errOut)
		}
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
			if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
				t.Error(err)
			}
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
	if code == 0 || len(calls) != 2 {
		t.Fatalf("got %d calls, code %d, %s", len(calls), code, out)
	}
	first, second := <-calls, <-calls
	if first.key == "" || first.key != second.key || first.req.PolicyRevision != 1 || second.req.PolicyRevision != 2 || first.req.ExecutionID != second.req.ExecutionID {
		t.Fatalf("unexpected retries: %+v %+v", first, second)
	}
}

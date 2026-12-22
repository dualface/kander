package remote_test

import (
	"bytes"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/version"
)

const singleBatch = "single-batch"

type writeRecord struct{ Method, Path, Claims, Publication string }

type writeLog struct {
	mu      sync.Mutex
	records []writeRecord
}

func (l *writeLog) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodGet {
			l.mu.Lock()
			l.records = append(l.records, writeRecord{r.Method, r.URL.Path, r.Header.Get(api.HeaderClaims), r.Header.Get(api.HeaderPublication)})
			l.mu.Unlock()
		}
		next.ServeHTTP(w, r)
	})
}

func (l *writeLog) take() []writeRecord {
	l.mu.Lock()
	defer l.mu.Unlock()
	records := l.records
	l.records = nil
	return records
}

type singleMember struct {
	t             *testing.T
	holder, other *remote.Session
	log           *writeLog
	ids           []string
	grant         api.ClaimGrant
}

func newSingleMember(t *testing.T) *singleMember {
	t.Helper()
	f := newClaimedReviewCard(t)
	f.publish("review-plan", f.plan("single-plan"))
	f.log.take()
	return f
}

func newClaimedReviewCard(t *testing.T) *singleMember {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	t.Setenv(remote.EnvCoordinatorExecutionID, "")
	t.Setenv(config.EnvLang, "en")
	t.Setenv(config.EnvLangCLI, "1")
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "server"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	log := &writeLog{}
	httpServer := httptest.NewServer(log.wrap(srv.Handler()))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	a, _ := client.New(httpServer.URL, "host-a")
	b, _ := client.New(httpServer.URL, "host-b")
	info, err := a.Register(t.Context(), "single-member", "")
	testassert.NoErr(t, err)
	open := func(c *client.Client, name string) *remote.Session {
		s := &remote.Session{Client: c, Project: c.Project(info.ID), Info: info, ServerURL: httpServer.URL, Home: filepath.Join(t.TempDir(), name)}
		testassert.NoErr(t, os.MkdirAll(s.Home, 0o700))
		return s
	}
	f := &singleMember{t: t, holder: open(a, "holder"), other: open(b, "other"), log: log}
	card := f.todo("single-card")
	f.grant, err = f.holder.Project.Claim(t.Context(), "", card.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: a.ClientID(), ExecutionID: "execution-host-a", Owner: "codex"})
	testassert.NoErr(t, err)
	f.ids = []string{card.TaskID}
	credential := remote.Credential{ServerURL: httpServer.URL, ClientID: a.ClientID(), ProjectID: info.ID, TaskID: card.TaskID, ExecutionID: f.grant.Claim.ExecutionID, Generation: f.grant.Claim.Generation, Token: f.grant.Token}
	testassert.NoErr(t, f.holder.SaveCredential(credential))
	f.log.take()
	return f
}

func (f *singleMember) todo(slug string) api.Task {
	f.t.Helper()
	task, err := f.holder.Project.NewTask(f.t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Review a single member", Language: "en"})
	testassert.NoErr(f.t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\n", 1)
	if task, err = f.holder.Project.PutDocument(f.t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil); err != nil {
		f.t.Fatal(err)
	}
	if task, err = f.holder.Project.Move(f.t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil); err != nil {
		f.t.Fatal(err)
	}
	return task
}

func (f *singleMember) plan(id string) board.ReviewPlan {
	return board.ReviewPlan{Schema: 1, PlanID: id, Sealed: true, Author: "codex", Basis: "single member", CWD: "/host-a/clone", ReportLanguage: "en", TaskIDs: f.ids, Batches: []board.ReviewPlanBatch{{BatchID: singleBatch, TaskIDs: f.ids, Base: "N/A", TargetCommit: "N/A", Requirements: map[string]string{"PMQA": "N/A: fixture", "Security": "N/A: repository policy"}}}}
}

func (f *singleMember) publish(operation string, plan board.ReviewPlan) {
	f.t.Helper()
	proof, err := f.holder.ReviewAuthority(f.t.Context(), operation, plan, f.ids)
	testassert.NoErr(f.t, err)
	testassert.NoErr(f.t, testassert.ErrOf(f.holder.Project.ReviewPlan(f.t.Context(), client.NewKey(), plan, proof)))
}

func (f *singleMember) revision() uint64 {
	f.t.Helper()
	task, err := f.holder.Project.Show(f.t.Context(), f.ids[0])
	testassert.NoErr(f.t, err)
	return task.Revision
}

func (f *singleMember) requests() []api.CollabRequest {
	f.t.Helper()
	requests, err := f.holder.Project.Requests(f.t.Context(), f.ids[0])
	testassert.NoErr(f.t, err)
	return requests
}

func (f *singleMember) closeBody() map[string]any {
	f.t.Helper()
	raw, err := f.holder.Project.ReviewBatchView(f.t.Context(), singleBatch)
	testassert.NoErr(f.t, err)
	var view board.ReviewBatchView
	testassert.NoErr(f.t, json.Unmarshal(raw, &view))
	request := board.ReviewCloseRequest{BatchID: singleBatch, ExpectedRevision: view.Batch.Revision, ViewHash: board.ReviewViewDigest(view), Author: "codex", Roles: map[string]board.ReviewRoleConclusion{}}
	edges, _, err := board.ReviewClosureEdges(view, request)
	testassert.NoErr(f.t, err)
	evidence := board.ReviewGitEvidence{CWD: "/host-a/clone", Head: "N/A", NotApplicable: "review-plan: all roles explicitly N/A; no Git target", VerifiedAt: time.Now().UTC().Format(time.RFC3339Nano), Edges: edges}
	return map[string]any{"request": request, "evidence": evidence}
}

func TestHolderRunsSingleMemberAggregateWithDirectProof(t *testing.T) {
	f := newSingleMember(t)
	testassert.NoErr(t, testassert.ErrOf(f.holder.AggregateReview(t.Context(), singleBatch)), "holder needed more than its own proof")
	var writes []writeRecord
	for _, record := range f.log.take() {
		if strings.HasSuffix(record.Path, "/aggregate") {
			writes = append(writes, record)
		}
	}
	testassert.False(t, len(writes) != 1 || writes[0].Claims == "" || writes[0].Publication != "", "aggregate did not carry only the direct proof: %+v", writes)
	testassert.Eq(t, len(f.requests()), 0, "holder created a confirmation request for itself")
}

func TestHolderRunsSingleMemberAggregateWithoutReplayRecords(t *testing.T) {
	f := newSingleMember(t)
	root, err := f.holder.LocalDataRoot()
	testassert.NoErr(t, err)
	testassert.NoErr(
		t, os.RemoveAll(filepath.Join(root, "review-operations")))
	testassert.NoErr(t, os.WriteFile(filepath.Join(root, "review-operations"), nil, 0o600))
	testassert.NoErr(t, testassert.ErrOf(f.holder.AggregateReview(t.Context(), singleBatch)), "holder depended on the replay records")
}

type originCase struct {
	name    string
	urls    []string
	rewrite bool
}

func unsafeOriginCases() []originCase {
	return []originCase{
		{name: "password", urls: []string{"https://kander-secret-user:kander-secret-token@example.invalid/x.git"}},
		{name: "username", urls: []string{"https://kander-secret-token@example.invalid/x.git"}},
		{name: "query", urls: []string{"https://example.invalid/x.git?token=kander-secret-token"}},
		{name: "multiple", urls: []string{"https://example.invalid/x.git", "https://example.invalid/y.git"}},
		{name: "insteadOf", urls: []string{"https://example.invalid/x.git"}, rewrite: true},
	}
}
func (tc originCase) apply(t *testing.T, repo string) {
	t.Helper()
	localInitGit(t, "-C", repo, "config", "--replace-all", "remote.origin.url", tc.urls[0])
	for _, url := range tc.urls[1:] {
		localInitGit(t, "-C", repo, "config", "--add", "remote.origin.url", url)
	}
	if tc.rewrite {
		localInitGit(t, "-C", repo, "config", "url.https://kander-secret-user:kander-secret-token@example.invalid/.insteadOf", "https://example.invalid/")
	}
}
func (tc originCase) assertPrivate(t *testing.T, text string) {
	t.Helper()
	urls := tc.urls
	if tc.rewrite {
		urls = []string{"https://kander-secret-user:kander-secret-token@example.invalid/x.git"}
	}
	for _, value := range append(append([]string{}, urls...), "kander-secret-user", "kander-secret-token") {
		testassert.NotContains(t, text, value, "origin leaked")
	}
}

type originRequests struct {
	mu            sync.Mutex
	lines         []string
	registrations int
}

func originService(t *testing.T) (string, *originRequests) {
	t.Helper()
	service, err := server.Open(server.Options{DataDir: t.TempDir(), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	t.Cleanup(func() { service.Close() })
	requests := &originRequests{}
	hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		body, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			w.WriteHeader(500)
			return
		}
		r.Body = io.NopCloser(bytes.NewReader(body))
		requests.mu.Lock()
		requests.lines = append(requests.lines, r.Method+" "+r.URL.String()+" "+string(body))
		if r.Method == http.MethodPost && r.URL.Path == "/api/v1/projects" {
			requests.registrations++
		}
		requests.mu.Unlock()
		service.Handler().ServeHTTP(w, r)
	}))
	t.Cleanup(hs.Close)
	return hs.URL, requests
}
func (r *originRequests) reset() {
	r.mu.Lock()
	defer r.mu.Unlock()
	r.lines = nil
	r.registrations = 0
}
func (r *originRequests) snapshot() (string, int) {
	r.mu.Lock()
	defer r.mu.Unlock()
	return strings.Join(r.lines, "\n"), r.registrations
}

func originConfig(t *testing.T) *config.Config {
	t.Helper()
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	return cfg
}

func TestUnsafeOriginLocalSessionsAndInit(t *testing.T) {
	for _, tc := range unsafeOriginCases() {
		t.Run(tc.name, func(t *testing.T) {
			localInitIsolation(t)
			url, requests := originService(t)
			pc := localInitClient(t, url, nil)
			repo := localInitRepository(t)
			localInitGit(t, "-C", repo, "remote", "remove", "origin")
			t.Chdir(repo)
			code, out, errOut := localInitCommand(remote.NewInitCommand, "--json")
			testassert.Eq(t, code, 0, "setup: %d %s %s", code, out, errOut)
			binding, err := remote.ResolveRepositoryBinding(t.Context(), pc.home, repo, true)
			testassert.NoErr(t, err)
			tc.apply(t, repo)
			requests.reset()
			cfg := originConfig(t)
			session, err := remote.Open(t.Context(), cfg, repo)
			testassert.False(t, err != nil || session.Info.Remote != binding.Local, "open: %+v %v", session, err)
			testassert.NoErr(t, testassert.ErrOf(remote.OpenReadOnly(t.Context(), cfg, repo)), "read-only")
			for _, args := range [][]string{{"--json"}, {"--local"}} {
				code, out, errOut = localInitCommand(remote.NewInitCommand, args...)
				testassert.Eq(t, code, 0, "init %v: %d %s %s", args, code, out, errOut)
				if args[0] == "--json" {
					var result struct {
						Binding string `json:"binding"`
					}
					err := json.Unmarshal([]byte(out), &result)
					testassert.False(t, err != nil || result.Binding != "local", "result %s: %v", out, err)
				}
				tc.assertPrivate(t, out+errOut)
			}
			text, _ := requests.snapshot()
			tc.assertPrivate(t, text)
		})
	}
}

func TestUnsafeOriginRefusesOtherBindings(t *testing.T) {
	for _, kind := range []string{"origin", "missing", "unbound", "other-local"} {
		for _, tc := range unsafeOriginCases() {
			t.Run(kind+"/"+tc.name, func(t *testing.T) {
				localInitIsolation(t)
				url, requests := originService(t)
				localInitClient(t, url, nil)
				repo := localInitRepository(t)
				t.Chdir(repo)
				c, err := client.New(url, "setup")
				testassert.NoErr(t, err)
				if kind != "missing" {
					req := api.RegisterProject{Name: "golf"}
					if kind == "origin" {
						req.Remote = "https://example.invalid/original.git"
					}
					if kind == "other-local" {
						req.Local = api.LocalRemote("other", strings.Repeat("a", 64))
					}
					testassert.NoErr(t, testassert.ErrOf(c.RegisterBinding(t.Context(), req)))
				}
				tc.apply(t, repo)
				requests.reset()
				cfg := originConfig(t)
				_, err = remote.Open(t.Context(), cfg, repo)
				if kind == "other-local" {
					testassert.False(t, !api.IsCode(err, api.CodeProjectMismatch) || !strings.Contains(err.Error(), "kander project rebind --local"), "mismatch: %v", err)
					return
				}
				testassert.ErrIs(t, err, remote.ErrUnsafeOrigin, "open")
				if kind == "origin" {
					testassert.Eq(t, err.Error(), config.Text("remote.git_unsafe_origin"))
					testassert.ErrIs(t, testassert.ErrOf(remote.OpenReadOnly(t.Context(), cfg, repo)), remote.ErrUnsafeOrigin, "read-only origin")
				} else if !strings.Contains(err.Error(), "kander init --local") {
					t.Fatalf("missing hint: %v", err)
				}
				code, out, errOut := localInitCommand(remote.NewInitCommand)
				testassert.Eq(t, code, 1, "init: %d %s %s", code, out, errOut)
				tc.assertPrivate(t, out+errOut)
				text, posts := requests.snapshot()
				tc.assertPrivate(t, text)
				testassert.Eq(t, posts, 0, "refused origin sent")
				info, err := c.ProjectByName(t.Context(), "golf")
				if kind == "missing" {
					testassert.True(t, api.IsCode(err, api.CodeNotFound), "created project: %+v %v", info, err)
					requests.reset()
					code, out, errOut = localInitCommand(remote.NewInitCommand, "--local")
					testassert.Eq(t, code, 0, "explicit: %d %s %s", code, out, errOut)
					tc.assertPrivate(t, out+errOut)
					text, _ = requests.snapshot()
					tc.assertPrivate(t, text)
					info, err = c.ProjectByName(t.Context(), "golf")
					home, homeErr := remote.Home()
					testassert.NoErr(t, homeErr)
					binding, bindingErr := remote.ResolveRepositoryBinding(t.Context(), home, repo, true)
					testassert.False(t, err != nil || info.Remote != binding.Local || !errors.Is(bindingErr, remote.ErrUnsafeOrigin), "explicit binding %+v %+v: %v %v", info, binding, err, bindingErr)
				} else if kind == "unbound" && (err != nil || info.Remote != "") {
					t.Fatalf("bound project: %+v %v", info, err)
				}
			})
		}
	}
}

func TestUnsafeOriginInitLocalizedHint(t *testing.T) {
	for _, lang := range []string{"en", "cn", "ja"} {
		t.Run(lang, func(t *testing.T) {
			localInitIsolation(t)
			localInitClient(t, localInitService(t), func(cfg *config.Config) { cfg.Language = lang })
			repo := localInitRepository(t)
			unsafeOriginCases()[0].apply(t, repo)
			t.Chdir(repo)
			code, out, errOut := localInitCommand(remote.NewInitCommand)
			testassert.False(t, code != 1 || !strings.Contains(out+errOut, "kander init --local"), "hint: %d %s %s", code, out, errOut)
		})
	}
}

func TestUnsafeOriginRegistrationResponseRechecked(t *testing.T) {
	for _, next := range []string{"https://example.invalid/changed.git", ""} {
		t.Run(next, func(t *testing.T) {
			localInitIsolation(t)
			hs := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if r.URL.Path == "/api/v1/version" {
					_ = json.NewEncoder(w).Encode(api.VersionInfo{Protocol: api.ProtocolVersion, MinProtocol: api.MinProtocolVersion, ServerVersion: version.String()})
					return
				}
				info := api.Project{ID: api.ProjectID("golf"), Name: "golf", Remote: api.LocalRemote("host", strings.Repeat("a", 64))}
				if r.Method == http.MethodPost {
					info.Remote = next
				}
				_ = json.NewEncoder(w).Encode(info)
			}))
			defer hs.Close()
			localInitClient(t, hs.URL, nil)
			repo := localInitRepository(t)
			unsafeOriginCases()[0].apply(t, repo)
			testassert.ErrIs(t, testassert.ErrOf(remote.Open(t.Context(), originConfig(t), repo)), remote.ErrUnsafeOrigin, "changed binding accepted")
		})
	}
}

func TestLocalSessionsSSHOrigin(t *testing.T) {
	for _, origin := range []string{"ssh://git@example.invalid/x.git", "git@example.invalid:x.git"} {
		for _, local := range []bool{false, true} {
			t.Run(origin+map[bool]string{false: "/origin", true: "/local"}[local], func(t *testing.T) {
				localInitIsolation(t)
				url := localInitService(t)
				pc := localInitClient(t, url, nil)
				repo := localInitRepository(t)
				localInitGit(t, "-C", repo, "remote", "set-url", "origin", origin)
				req := api.RegisterProject{Name: "golf", Remote: origin}
				if local {
					binding, err := remote.ResolveRepositoryBinding(t.Context(), pc.home, repo, false)
					testassert.NoErr(t, err)
					req.Local, req.Mode = binding.Local, "local"
				}
				c, _ := client.New(url, "setup")
				testassert.NoErr(t, testassert.ErrOf(c.RegisterBinding(t.Context(), req)))
				testassert.NoErr(t, testassert.ErrOf(remote.Open(t.Context(), originConfig(t), repo)))
			})
		}
	}
}

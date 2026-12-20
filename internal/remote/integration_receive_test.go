package remote_test

import (
	"bytes"
	"encoding/json"
	"io"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command/commandtest"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
	"github.com/spf13/cobra"
)

func integrationDropAction(t *testing.T, action string, enabled *atomic.Bool) func(http.ResponseWriter, *http.Request, http.Handler) bool {
	return interruptIntegrationAction(t, action, true, enabled, nil)
}

func interruptIntegrationAction(t *testing.T, action string, committed bool, enabled *atomic.Bool, observe func(string, api.IntegrationCommand)) func(http.ResponseWriter, *http.Request, http.Handler) bool {
	return func(w http.ResponseWriter, r *http.Request, next http.Handler) bool {
		if !enabled.Load() || r.Method != http.MethodPost || !strings.HasSuffix(r.URL.Path, api.IntegrationID("refs/heads/v2")) {
			return false
		}
		data, err := io.ReadAll(r.Body)
		if err != nil {
			t.Error(err)
			return false
		}
		r.Body = io.NopCloser(bytes.NewReader(data))
		var command api.IntegrationCommand
		if json.Unmarshal(data, &command) != nil || command.Action != action {
			return false
		}
		if observe != nil {
			observe(r.Header.Get(api.HeaderIdempotencyKey), command)
		}
		if committed {
			response := httptest.NewRecorder()
			next.ServeHTTP(response, r)
			if response.Code != http.StatusOK {
				t.Errorf("action %s before dropped response: %d %s", action, response.Code, response.Body.String())
			}
		}
		w.WriteHeader(http.StatusServiceUnavailable)
		return true
	}
}
func TestIntegrationRecoversLostReleaseResponseWithoutStrandingTarget(t *testing.T) {
	f := newIntegrationFixture(t)
	var enabled atomic.Bool
	enabled.Store(true)
	f.intercept = integrationDropAction(t, "pushing", &enabled)
	options := f.options("lost-release-response")
	testassert.Err(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, options)), "push intent response was not hidden")
	credentials, err := remote.Credentials(f.a.Home)
	testassert.NoErr(t, err)
	removed := false
	for _, c := range credentials {
		if c.ResourceKind == "integration" {
			testassert.NoErr(t, remote.RemoveCredential(f.a.Home, c))
			removed = true
		}
	}
	testassert.True(t, removed, "no integration credential before recovery")
	f.intercept = integrationDropAction(t, "release", &enabled)
	testassert.Err(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, options)), "release response was not hidden")
	stored, err := f.b.Project.Integration(t.Context(), api.IntegrationID(options.TargetRef))
	testassert.False(t, err != nil || stored.Status != api.ClaimReleased || stored.Phase != "uncertain", "uncertain release: %+v %v", stored, err)
	enabled.Store(false)
	reopened := *f.a
	result, err := reopened.Integrate(t.Context(), f.first, options)
	testassert.False(t, err != nil || result.Phase != "integrated" || result.Generation != stored.Generation+1, "release receipt recovery: %+v %v", result, err)
}
func TestIntegrationInspectsRemoteWhenSuccessfulPushReturnsFailure(t *testing.T) {
	testkit.SkipOnWindows(t, "POSIX Git wrapper fixture")
	f := newIntegrationFixture(t)
	git, err := exec.LookPath("git")
	testassert.NoErr(t, err)
	wrappers := filepath.Join(f.root, "bin")
	testassert.NoErr(t, os.Mkdir(wrappers, 0700))
	script := `#!/bin/sh
integration_push=0
integration_target=0
for integration_arg do
 case "$integration_arg" in push) integration_push=1;; *:refs/heads/v2) integration_target=1;; esac
done
"$KANDER_TEST_REAL_GIT" "$@"
integration_status=$?
if [ "$integration_push" = 1 ] && [ "$integration_target" = 1 ] && [ "$integration_status" = 0 ]; then
 printf 'pushed\n' >> "$KANDER_TEST_PUSH_COUNT"
 exit 1
fi
exit "$integration_status"
`
	testassert.NoErr(t, os.WriteFile(filepath.Join(wrappers, "git"), []byte(script), 0700))
	count := filepath.Join(f.root, "push-count")
	t.Setenv("KANDER_TEST_REAL_GIT", git)
	t.Setenv("KANDER_TEST_PUSH_COUNT", count)
	t.Setenv("PATH", wrappers+string(os.PathListSeparator)+os.Getenv("PATH"))
	options := f.options("push-returned-failure")
	result, err := f.a.Integrate(t.Context(), f.first, options)
	testassert.False(t, err != nil || result.Phase != "integrated", "actual remote success was not reconciled: %+v %v", result, err)
	testassert.NoErr(t, testassert.ErrOf(f.a.Integrate(t.Context(), f.first, options)))
	data, err := os.ReadFile(count)
	testassert.False(t, err != nil || string(data) != "pushed\n", "unexpected physical push count: %q %v", data, err)
}

func TestMergeVersionFailureFollowsRepositoryBinding(t *testing.T) {
	for _, local := range []bool{false, true} {
		t.Run(map[bool]string{false: "origin", true: "local"}[local], func(t *testing.T) {
			var f *integrationFixture
			if local {
				f = newLocalIntegrationFixture(t, false)
			} else {
				f = newIntegrationGitFixture(t)
			}
			f.reviewedTask()
			f.mergeIdentity()
			if local {
				commitFile(t, f.second, "other.txt", "foreign\n", "Foreign work")
			} else {
				f.advanceTarget("other.txt")
			}
			f.gitWrapper(`for a do case "$a" in merge-tree) exit 129;; esac; done
exec "$KANDER_TEST_REAL_GIT" "$@"
`)
			_, err := f.a.Integrate(t.Context(), f.first, f.options("old-git-message"))
			id := "remote.integration_auto_merge_git_version"
			if local {
				id = "remote.local_integration_auto_merge_git_version"
			}
			if err == nil || err.Error() != config.Text(id, "2.38") {
				t.Fatalf("message=%v want %s", err, config.Text(id, "2.38"))
			}
		})
	}
}

type serviceClient struct {
	home, config string
}

func newServiceClient(t *testing.T, serverURL string, adjust func(*config.Config)) serviceClient {
	t.Helper()
	root := t.TempDir()
	c := serviceClient{home: filepath.Join(root, "client"), config: filepath.Join(root, "config.json")}
	c.use(t)
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Language = "en"
	cfg.Server.URL = serverURL
	cfg.Project.Name = "golf"
	if adjust != nil {
		adjust(cfg)
	}
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	return c
}

func (c serviceClient) use(t *testing.T) {
	t.Setenv(remote.EnvClientHome, c.home)
	t.Setenv(config.EnvConfig, c.config)
}

func runService(build func() *cobra.Command, args ...string) (int, string, string) {
	return commandtest.Capture(func() int { return commandtest.Run(build(), args...) })
}

func serviceList() *cobra.Command { return remote.NewListCommand(nil) }

type policyServer struct {
	t      *testing.T
	data   string
	addr   string
	srv    *server.Server
	http   *httptest.Server
	wrap   func(http.Handler) http.Handler
	closed bool
}

func startPolicyServer(t *testing.T, wrap func(http.Handler) http.Handler) *policyServer {
	t.Helper()
	t.Setenv("XDG_DATA_HOME", t.TempDir())
	t.Chdir(t.TempDir())
	listener, err := net.Listen("tcp", "127.0.0.1:0")
	testassert.NoErr(t, err)
	s := &policyServer{t: t, data: t.TempDir(), addr: listener.Addr().String(), wrap: wrap}
	s.start(listener)
	t.Cleanup(s.stop)
	return s
}

func (s *policyServer) start(listener net.Listener) {
	s.t.Helper()
	srv, err := server.Open(server.Options{DataDir: s.data, Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(s.t, err)
	var handler http.Handler = srv.Handler()
	if s.wrap != nil {
		handler = s.wrap(handler)
	}
	s.srv = srv
	s.http = &httptest.Server{Listener: listener, Config: &http.Server{Handler: handler}}
	s.http.Start()
	s.closed = false
}

func (s *policyServer) stop() {
	if s.closed {
		return
	}
	s.http.Close()
	_ = s.srv.Close()
	s.closed = true
}

func (s *policyServer) restart() {
	s.t.Helper()
	s.stop()
	listener, err := net.Listen("tcp", s.addr)
	if err != nil {
		s.t.Skip("the loopback port could not be bound again:", err)
	}
	s.start(listener)
}

func (s *policyServer) url() string { return "http://" + s.addr }

func loadedConfig(t *testing.T) *config.Config {
	t.Helper()
	config.ForgetServerPolicies()
	cfg, err := config.Load(false)
	testassert.NoErr(t, err)
	return cfg
}

func hasNotice(cfg *config.Config, code string) bool {
	for _, n := range cfg.Policy.Notices {
		if n.Code == code {
			return true
		}
	}
	return false
}

func openSession(t *testing.T) *remote.Session {
	t.Helper()
	cfg := loadedConfig(t)
	dir, _ := os.Getwd()
	session, err := remote.OpenWith(t.Context(), cfg, dir, remote.OpenOptions{QuietPolicy: true})
	testassert.NoErr(t, err)
	return session
}

func TestPolicyIsSharedByTwoClients(t *testing.T) {
	srv := startPolicyServer(t, nil)
	a := newServiceClient(t, srv.url(), func(cfg *config.Config) { cfg.ReviewStages["large"]["PMQA"] = "required" })
	b := newServiceClient(t, srv.url(), func(cfg *config.Config) { cfg.ReviewStages["large"]["PMQA"] = "skip" })

	for _, c := range []struct {
		client serviceClient
		mode   string
	}{{a, "required"}, {b, "skip"}} {
		c.client.use(t)
		code, _, errOut := runService(serviceList)
		testassert.False(t, code != 0 || !strings.Contains(errOut, "kander policy init"), "list: code=%d err=%q", code, errOut)
		cfg := loadedConfig(t)
		testassert.False(t, cfg.ReviewStages["large"]["PMQA"] != c.mode || cfg.Policy.Status().Source != config.PolicySourceLocal || !hasNotice(cfg, config.NoticePolicyUnset), "unset client: stages %v policy %+v", cfg.ReviewStages, cfg.Policy)
	}

	a.use(t)
	if code, out, errOut := runService(remote.NewPolicyCommand, "init", "--yes"); code != 0 || !strings.Contains(out, "revision 1") {
		t.Fatalf("init: code=%d out=%q err=%q", code, out, errOut)
	}
	b.use(t)
	if code, _, errOut := runService(serviceList); code != 0 || strings.Contains(errOut, "kander policy init") {
		t.Fatalf("list after init: code=%d err=%q", code, errOut)
	}
	cfg := loadedConfig(t)
	if cfg.ReviewStages["large"]["PMQA"] != "required" || cfg.Policy.Status().Revision != 1 || cfg.Policy.Status().Source != config.PolicySourceServerCache {
		t.Fatalf("B after A's init: stages %v policy %+v", cfg.ReviewStages, cfg.Policy.Status())
	}
	testassert.True(t, hasNotice(cfg, config.NoticePolicyOverride), "B's replaced local value is not listed: %+v", cfg.Policy.Notices)
	data, err := os.ReadFile(b.config)
	testassert.False(t, err != nil || !strings.Contains(string(data), `"skip"`), "B's config.json changed: %s %v", data, err)

	writeFrom := func(s *remote.Session, read api.ProjectPolicy, mode string) error {
		values := testkit.UnmarshalJSON[map[string]any](t, read.Values)
		values["git"] = map[string]any{"branch_mode": mode}
		raw, _ := json.Marshal(values)
		_, err := s.Project.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: read.Revision, Values: raw})
		return err
	}
	var sessions []*remote.Session
	var reads []api.ProjectPolicy
	for _, c := range []serviceClient{a, b} {
		c.use(t)
		s := openSession(t)
		read, err := s.Project.Policy(t.Context())
		testassert.False(t, err != nil || read.Revision != 1, "read %+v %v", read, err)
		sessions, reads = append(sessions, s), append(reads, read)
	}
	testassert.NoErr(t, writeFrom(sessions[0], reads[0], "main-only"))
	if err := writeFrom(sessions[1], reads[1], "main-develop"); !api.IsCode(err, api.CodePolicyRevisionConflict) {
		t.Fatalf("the second writer got %v", err)
	}

	a.use(t)
	_, before, _ := runService(remote.NewPolicyCommand, "show", "--json")
	srv.restart()
	code, after, errOut := runService(remote.NewPolicyCommand, "show", "--json")
	testassert.False(t, code != 0 || after != before || !strings.Contains(after, `"revision":2`), "show after restart: code=%d before=%q after=%q err=%q", code, before, after, errOut)
}

func TestOpenAppliesTheRegistrationPolicyWithoutAnotherRequest(t *testing.T) {
	var policyRequests atomic.Int32
	srv := startPolicyServer(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/policy") && r.Method == http.MethodGet {
				policyRequests.Add(1)
			}
			next.ServeHTTP(w, r)
		})
	})
	newServiceClient(t, srv.url(), func(cfg *config.Config) { cfg.Git.BranchMode = "main-only" })
	code, _, errOut := runService(remote.NewPolicyCommand, "init", "--yes")
	testassert.False(t, code != 0, "init: %s", errOut)
	newServiceClient(t, srv.url(), func(cfg *config.Config) { cfg.Git.BranchMode = "main-develop" })
	cfg := loadedConfig(t)
	testassert.Eq(t, cfg.Git.BranchMode, "main-develop", "a client without a cache used")
	before := policyRequests.Load()
	dir, _ := os.Getwd()
	session, err := remote.Open(t.Context(), cfg, dir)
	testassert.NoErr(t, err)
	testassert.False(t, cfg.Git.BranchMode != "main-only" || cfg.Policy.Source != config.PolicySourceServer || cfg.Policy.Revision != 1, "Open did not apply the policy: %q %+v", cfg.Git.BranchMode, cfg.Policy)
	testassert.Eq(t, policyRequests.Load(), before, "Open sent a separate policy request")
	cache := config.ReadPolicyCache(session.Home, session.ServerURL, session.Info.ID)
	testassert.False(t, cache.Status != config.PolicyCacheSet || cache.Snapshot.Revision != 1, "cache %+v", cache)

	got := remote.CredentialPolicy(session.Home, remote.Credential{ServerURL: session.ServerURL, ProjectID: session.Info.ID})
	testassert.False(t, got.Status != config.PolicyCacheSet, "credential cache %+v", got)
}

func TestPrepareRetryAfterUpgradeRetainsOriginalVersion(t *testing.T) {
	f := newClaimedReviewCard(t)
	a, ids := f.holder, f.ids
	secret := strings.Repeat("a", 64)
	request := api.ReviewPrepare{
		Input:        board.ReviewInput{RunID: "replay-run", BatchID: "replay-batch", TaskIDs: ids, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "project:" + a.Info.ID, Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"},
		Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"},
		Originals:    map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")},
		Version:      "v-a",
		WriterHash:   board.ReviewDigest([]byte(secret)),
	}
	for i, version := range []string{"v-a", "v-b", "v-c", "v-d"} {
		request.Version = version
		recorded := ""
		if i == 1 {
			recorded = "v-a"
		}
		if i == 3 {
			request.Input.RunID = "another-run"
			request.Input.BatchID = "another-batch"
		}
		proof, err := a.PrepareReviewAuthority(t.Context(), request, ids, recorded)
		testassert.NoErr(t, err)
		testassert.Eq(t, proof.PublicationID, "")
		testassert.Eq(t, proof.Members[ids[0]].Generation, f.grant.Claim.Generation)
		proof.ReviewWriter = secret
		raw, err := a.Project.ReviewRuntime(t.Context(), client.NewKey(), request.Input.RunID, "prepare", request, proof)
		testassert.NoErr(t, err)
		prepared := testkit.UnmarshalJSON[board.ReviewPreparation](t, raw)
		testassert.Eq(t, prepared.Fresh, i == 0 || i == 3)
		want := "v-a"
		if i == 3 {
			want = "v-d"
		}
		testassert.Eq(t, prepared.Run.KanderVersion, want)
	}
	testassert.Eq(t, len(f.requests()), 0)
	for _, record := range f.log.take() {
		testassert.Eq(t, record.Publication, "")
		testassert.True(t, strings.HasSuffix(record.Path, "/prepare"), "unexpected write: %s", record.Path)
	}
}

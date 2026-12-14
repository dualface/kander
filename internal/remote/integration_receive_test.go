package remote_test

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"io/fs"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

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

// Git runs pre-receive inside the bare repository, after it has received the
// proposed update and before it locks the ref. Poll only for explicit signals.
const holdDeliveryPush = `#!/bin/sh
set -eu
while read -r old new ref; do
    test "$ref" = refs/heads/v2 || continue
    gate=$KANDER_TEST_WRITER
    mkdir "$gate"
    echo "$old $new $ref" > "$gate/input.tmp"
    mv "$gate/input.tmp" "$gate/input"
    while ! test -f "$gate/release"; do
        test ! -f abort-pushes || exit 1
        sleep 0.05
    done
done
`

type receiveGate struct {
	f       *integrationFixture
	ctx     context.Context
	workers sync.WaitGroup
}

func newReceiveGate(t *testing.T, f *integrationFixture) *receiveGate {
	t.Helper()
	t.Setenv("KANDER_TEST_PACKET_DIR", filepath.ToSlash(f.bare))
	hooks := filepath.Join(f.bare, "hooks")
	deliveryGit(t, f.bare, "config", "core.hooksPath", filepath.ToSlash(hooks))
	testassert.NoErr(t, os.WriteFile(filepath.Join(hooks, "pre-receive"), []byte(holdDeliveryPush), 0o700))
	for writer, clone := range map[string]string{"old": f.first, "new": f.second} {
		receive := "KANDER_TEST_WRITER=" + writer + " GIT_TRACE_PACKET=\"$KANDER_TEST_PACKET_DIR/" + writer + ".packets\" git-receive-pack"
		deliveryGit(t, clone, "config", "remote.origin.receivepack", receive)
	}
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	gate := &receiveGate{f: f, ctx: ctx}
	t.Cleanup(func() {
		testassert.CheckNoErr(t, os.WriteFile(filepath.Join(f.bare, "abort-pushes"), nil, 0o600))
		cancel()
		gate.workers.Wait()
	})
	return gate
}

type deliveryReply struct {
	record api.Integration
	err    error
}

func (g *receiveGate) start(session *remote.Session, clone string, opts remote.IntegrationOptions) <-chan deliveryReply {
	reply := make(chan deliveryReply, 1)
	g.workers.Go(func() {
		record, err := session.Integrate(g.ctx, clone, opts)
		reply <- deliveryReply{record, err}
	})
	return reply
}

func (g *receiveGate) arrived(t *testing.T, writer string, reply <-chan deliveryReply, ref string) {
	t.Helper()
	ticker := time.NewTicker(10 * time.Millisecond)
	defer ticker.Stop()
	for {
		input, err := os.ReadFile(filepath.Join(g.f.bare, writer, "input"))
		if err == nil {
			testassert.Eq(t, strings.TrimSpace(string(input)), g.f.base+" "+g.f.commit+" "+ref, "%s received %q", writer, input)
			return
		}
		testassert.ErrIs(t, err, os.ErrNotExist)
		select {
		case result := <-reply:
			t.Fatalf("%s returned before remote received the push: %v", writer, result.err)
		case <-g.ctx.Done():
			t.Fatal(g.ctx.Err())
		case <-ticker.C:
		}
	}
}

func (g *receiveGate) release(t *testing.T, writer string) {
	t.Helper()
	testassert.NoErr(t, os.WriteFile(filepath.Join(g.f.bare, writer, "release"), nil, 0o600))
}

func (g *receiveGate) result(t *testing.T, reply <-chan deliveryReply) deliveryReply {
	t.Helper()
	select {
	case result := <-reply:
		return result
	case <-g.ctx.Done():
		t.Fatal(g.ctx.Err())
		return deliveryReply{}
	}
}

// Inspect the receiving Git process's report-status packets. Each target
// command must have exactly one reply; evidence-ref packets are unrelated.
func (g *receiveGate) checkStatus(t *testing.T, writer, ref, want string) {
	t.Helper()
	data := []byte(testkit.ReadFile(t, filepath.Join(g.f.bare, writer+".packets")))
	var got []string
	for line := range strings.SplitSeq(string(data), "\n") {
		_, payload, found := strings.Cut(line, "receive-pack> ")
		fields := strings.Fields(payload)
		if found && len(fields) >= 2 && fields[1] == ref && (fields[0] == "ok" || fields[0] == "ng") {
			got = append(got, fields[0])
		}
	}
	testassert.Eq(t, strings.Join(got, " "), want, "%s Git status for %s: got %q, want %q", writer, ref, got, want)
}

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

// A group with one reviewed commit still freezes the entire roster. Run the
// normal coordinator command path against both supported Git transports.
func TestPagedGroupDeliveryThroughGitTransports(t *testing.T) {
	for _, transport := range []string{"origin", "local"} {
		t.Run(transport, func(t *testing.T) {
			var f *integrationFixture
			var restrictListing atomic.Bool
			var denials atomic.Int32
			if transport == "local" {
				f = newLocalIntegrationFixture(t, true)
			} else {
				f = newIntegrationGitFixtureWithHooks(t, server.Hooks{Authorize: func(_ context.Context, req server.Request) error {
					if restrictListing.Load() && req.Pattern == "GET /api/v1/projects/{project}/tasks" {
						denials.Add(1)
						return errors.New("project enumeration disabled")
					}
					return nil
				}})
			}
			s, ctx := f.a, t.Context()
			const group = "20261209-paged-delivery-group"
			contributors, owners := integrationGroupCardsOf(t, f, group, []*remote.Session{s})
			taskID := contributors[0]
			f.credential = owners[0]
			testassert.NoErr(t, testassert.ErrOf(s.PublishCommit(ctx, f.first, taskID, f.commit, f.credential)))
			task, err := s.Project.Move(ctx, "", taskID, api.Move{State: "review", DeliveryCommit: f.commit}, f.credential.Claim())
			testassert.NoErr(t, err)
			f.closeReviewPlan(task)
			ids := slices.Clone(contributors)
			for i := range api.RosterPartLimit {
				card, err := s.Project.NewTask(ctx, "", api.NewTask{Type: "feature", Slug: fmt.Sprintf("withdraw-%03d", i), Title: "Withdraw work from group delivery", Language: "en"})
				testassert.NoErr(t, err)
				text := strings.Replace(card.Text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
				_, err = s.Project.PutDocument(ctx, "", card.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: card.Revision}, nil)
				testassert.NoErr(t, err)
				_, err = s.Project.Move(ctx, "", card.TaskID, api.Move{State: "archived", Result: "cancelled", Reason: "withdraw scope", Decision: "withdraw-scope"}, nil)
				testassert.NoErr(t, err)
				ids = append(ids, card.TaskID)
			}
			_, err = s.AcquireCoordinator(ctx, board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "paged-group", Basis: "deliver the complete group", Members: ids}, "coordinate the group")
			testassert.NoErr(t, err)
			opts := remote.IntegrationOptions{OperationID: "paged-real-git", Purpose: "deliver", TargetRef: "refs/heads/v2", Commit: f.commit, GroupID: group, Decision: "publish reviewed work"}
			if transport == "origin" {
				var mu sync.Mutex
				parts := 0
				upload := ""
				f.intercept = func(w http.ResponseWriter, r *http.Request, _ http.Handler) bool {
					if !strings.HasSuffix(r.URL.Path, "/parts") {
						return false
					}
					mu.Lock()
					defer mu.Unlock()
					if upload == "" {
						upload = r.URL.Path
					} else if upload != r.URL.Path {
						t.Errorf("resume changed frozen upload: %s", r.URL.Path)
					}
					parts++
					if parts == 2 {
						w.WriteHeader(http.StatusServiceUnavailable)
						fmt.Fprint(w, `{"code":"not_ready","message":"upload interrupted"}`)
						return true
					}
					return false
				}
				_, err := s.Integrate(ctx, f.first, opts)
				testassert.True(t, api.IsCode(err, api.CodeNotReady), "expected interrupted second page: %v", err)
				f.restartServer(31 * time.Second)
				restrictListing.Store(true)
			}
			result, err := s.Integrate(ctx, f.first, opts)
			testassert.False(t, err != nil || result.Phase != "integrated" || result.ObservedTarget != f.commit, "integration %s %s: %v", result.Phase, result.ObservedTarget, err)
			if transport == "origin" && denials.Load() < 2 {
				t.Fatalf("expected restricted reads during ticket refresh and after grant, got %d", denials.Load())
			}
			restrictListing.Store(false)
			var roster []string
			for _, m := range result.Request.Members {
				roster = append(roster, m.TaskID)
				testassert.False(t, (m.TaskID == taskID) != (m.DeliveryCommit == f.commit) || m.TaskID != taskID && m.DeliveryCommit != "", "unexpected contribution from %s", m.TaskID)
			}
			testassert.True(t, slices.Equal(slices.Sorted(slices.Values(ids)), slices.Sorted(slices.Values(roster))), "Git delivery did not freeze the complete group")
			target := f.bare
			if transport == "local" {
				target = f.second
			}
			testassert.Eq(t, deliveryGit(t, target, "rev-parse", opts.TargetRef), f.commit, "target")
			testassert.False(t, transport == "local" && deliveryGit(t, f.bare, "rev-parse", opts.TargetRef) != f.base, "local delivery changed the decoy origin")
			again, err := s.Integrate(ctx, f.first, opts)
			testassert.False(t, err != nil || again.Request.ExecutionID != result.Request.ExecutionID || again.ObservedTarget != result.ObservedTarget, "replay did not return the original integration", err)
			f.completeGroupMembers(contributors, owners)
			list, err := s.Project.ListWithOptions(ctx, api.TaskListOptions{Group: group})
			testassert.False(t, err != nil || len(list.Tasks) != len(ids), "final roster: %d, %v", len(list.Tasks), err)
			for _, member := range list.Tasks {
				if member.TaskID == taskID {
					testassert.False(t, member.State != "done" || member.Result != "completed", "contributor failed to complete", member.TaskID)
				} else if member.State != "archived" || member.Result != "cancelled" {
					t.Fatal("lost cancellation", member.TaskID)
				}
			}
		})
	}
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

// serviceClient is one host against a real server: its own client home and scope configuration.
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

// policyServer is a real server in this process on a fixed loopback address, so a restart
// keeps the URL and the cache key of the clients.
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

// loadedConfig reads the configuration the way a later command does, which starts without the
// policy answers of the commands before it.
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

// The scenario of the card: two clients with different local review stages share one policy.
func TestPolicyIsSharedByTwoClients(t *testing.T) {
	srv := startPolicyServer(t, nil)
	a := newServiceClient(t, srv.url(), func(cfg *config.Config) { cfg.ReviewStages["large"]["PMQA"] = "required" })
	b := newServiceClient(t, srv.url(), func(cfg *config.Config) { cfg.ReviewStages["large"]["PMQA"] = "skip" })

	// 1. Unset: each client keeps its own values and is told so.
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

	// 2. A uploads its values; B takes them with its next command that opens the project.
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

	// 3. Two writers that read the same revision: one wins, the other gets the conflict.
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

	// 4. A restart keeps the policy.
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
	// The worker reads the same cache through an execution credential's project ID.
	got := remote.CredentialPolicy(session.Home, remote.Credential{ServerURL: session.ServerURL, ProjectID: session.Info.ID})
	testassert.False(t, got.Status != config.PolicyCacheSet, "credential cache %+v", got)
}

// preparedElsewhere is a review run prepared by a client of version v-a
// through a joint publication that another client confirmed.
type preparedElsewhere struct {
	t       *testing.T
	a, b    *remote.Session
	ids     []string
	dataDir string
	request api.ReviewPrepare
	secret  string
	id      string
}

func (p *preparedElsewhere) prepareRequest(version string) api.ReviewPrepare {
	request := p.request
	request.Version = version
	return request
}

func newPreparedElsewhere(t *testing.T) *preparedElsewhere {
	t.Helper()
	t.Setenv(remote.EnvExecutionID, "")
	a, b, ids, dataDir := publicationSessionsAt(t)
	secret := strings.Repeat("a", 64)
	p := &preparedElsewhere{t: t, a: a, b: b, ids: ids, dataDir: dataDir, secret: secret}
	p.request = api.ReviewPrepare{
		Input:        board.ReviewInput{RunID: "replay-run", BatchID: "replay-batch", TaskIDs: ids, Role: "PMQA", Reviewer: "codex", Model: "test", Effort: "high", CWD: "project:" + a.Info.ID, Base: strings.Repeat("a", 40), Commit: strings.Repeat("b", 40), ReportLanguage: "en"},
		Requirements: map[string]string{"PMQA": "required", "Security": "N/A: repository policy"},
		Originals:    map[string][]byte{"task-context.md": []byte("frozen task"), "review-context.md": []byte("context")},
		Version:      "v-a",
		WriterHash:   board.ReviewDigest([]byte(secret)),
	}
	_, err := a.PrepareReviewAuthority(t.Context(), p.prepareRequest("v-a"), ids, "")
	p.id = pendingPublicationID(t, err)
	testassert.NoErr(t, testassert.ErrOf(b.ConfirmReviewPublication(t.Context(), p.id, ids[1])))
	proof, err := a.PrepareReviewAuthority(t.Context(), p.prepareRequest("v-a"), ids, "")
	testassert.False(t, err != nil || proof.PublicationID != p.id, "confirmed prepare: %+v %v", proof, err)
	p.send(proof, p.prepareRequest("v-a"), true)
	return p
}

// send runs the prepare write with a proof and checks whether it launched.
func (p *preparedElsewhere) send(proof *client.Claim, request api.ReviewPrepare, fresh bool) {
	p.t.Helper()
	proof.ReviewWriter = p.secret
	raw, err := p.a.Project.ReviewRuntime(p.t.Context(), client.NewKey(), request.Input.RunID, "prepare", request, proof)
	var prepared board.ReviewPreparation
	if err == nil {
		err = json.Unmarshal(raw, &prepared)
	}
	testassert.False(p.t, err != nil || prepared.Fresh != fresh || prepared.Run.KanderVersion != "v-a", "prepare write: fresh=%v want %v, version %q: %v", prepared.Fresh, fresh, prepared.Run.KanderVersion, err)
}

func (p *preparedElsewhere) publications() int {
	p.t.Helper()
	count := 0
	err := filepath.WalkDir(p.dataDir, func(path string, d fs.DirEntry, err error) error {
		if err == nil && !d.IsDir() && filepath.Base(filepath.Dir(path)) == "publications" && strings.HasSuffix(path, ".json") {
			count++
		}
		return err
	})
	testassert.NoErr(p.t, err)
	return count
}

func (p *preparedElsewhere) requests() int {
	p.t.Helper()
	requests, err := p.a.Project.Requests(p.t.Context(), p.ids[1])
	testassert.NoErr(p.t, err)
	return len(requests)
}

// retryAs prepares the same run again as a client of another version and
// expects the completed publication back, with nothing new on the server.
func (p *preparedElsewhere) retryAs(version, recorded string) {
	p.t.Helper()
	publications, requests := p.publications(), p.requests()
	request := p.prepareRequest(version)
	proof, err := p.a.PrepareReviewAuthority(p.t.Context(), request, p.ids, recorded)
	testassert.False(p.t, err != nil || proof.PublicationID != p.id, "retry as %s named another publication: %+v %v", version, proof, err)
	if p.publications() != publications || p.requests() != requests {
		p.t.Fatalf("retry as %s created publications %d -> %d or requests %d -> %d", version, publications, p.publications(), requests, p.requests())
	}
	// The write carries the frozen material of the first prepare, so the run
	// keeps the version it was created with.
	p.send(proof, request, false)
}

func TestPrepareRetryAfterUpgradeFindsCompletedPublication(t *testing.T) {
	p := newPreparedElsewhere(t)
	p.retryAs("v-b", "v-a")
	p.retryAs("v-c", "")
}

func TestNewPrepareKeepsRequestVersionInPublication(t *testing.T) {
	p := newPreparedElsewhere(t)
	published, err := p.a.Project.Publication(t.Context(), p.id)
	testassert.NoErr(t, err)
	var payload api.ReviewPrepare
	if err := json.Unmarshal(published.Payload, &payload); err != nil || payload.Version != "v-a" {
		t.Fatalf("publication material lost the request version: %+v %v", payload, err)
	}

	// Another run is a new identity: its material names the new version and
	// gets a publication of its own.
	publications := p.publications()
	other := p.prepareRequest("v-b")
	other.Input.RunID = "replay-run-two"
	if _, err := p.a.PrepareReviewAuthority(t.Context(), other, p.ids, ""); pendingPublicationID(t, err) == p.id {
		t.Fatal("a new run reused the publication of another run")
	}
	testassert.Eq(t, p.publications(), publications+1, "publications")
}

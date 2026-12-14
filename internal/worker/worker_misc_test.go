package worker

import (
	"bytes"
	"context"
	"errors"
	"log/slog"
	"net"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workeranswerreplay"
	"github.com/dualface/kander/v2/internal/statemachine/workerdelivery"
	"github.com/dualface/kander/v2/internal/statemachine/workerhandover"
	"github.com/dualface/kander/v2/internal/statemachine/workerschedule"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func (h *harness) integration() (*client.Project, remote.Credential) {
	t := h.t
	cl, err := client.New(h.http.URL, "host-a")
	testassert.NoErr(t, err)
	info, err := cl.Register(t.Context(), "integration-worker", "git@example.invalid:integration.git")
	testassert.NoErr(t, err)
	p := cl.Project(info.ID)
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "integration-worker", Title: "Supervise an integration command", Language: "en"})
	testassert.NoErr(t, err)
	group := "20261112-worker-integration-group"
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	task, err = p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	task, err = p.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)
	testassert.NoErr(t, err)
	coordinator, err := p.ClaimGroup(t.Context(), "", group, api.GroupClaim{BranchMode: "main-develop", ExecutionID: "integration-coordinator", Request: board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "public-integration", Basis: "fixture", Members: []string{task.TaskID}}}, nil)
	testassert.NoErr(t, err)
	target := "refs/heads/group/" + group
	observation, err := p.IntegrationObservation(t.Context(), api.IntegrationID(target))
	testassert.NoErr(t, err)
	commit := strings.Repeat("a", 40)
	input := api.IntegrationRequest{Purpose: "initialize", TargetRef: target, BaseCommit: commit, Commit: commit, ExecutionID: "integration-command", ActorExecutionID: coordinator.Claim.ExecutionID, Decision: "explicitly initialize group target", ObservationTicket: observation.Ticket, Members: []api.IntegrationMember{{TaskID: task.TaskID, Revision: task.Revision}}, GroupID: group, Edges: []api.IntegrationEdge{{Ancestor: commit, Descendant: commit}}}
	grant, err := p.ClaimIntegration(t.Context(), "", input, client.Claim{Token: coordinator.Token, Generation: coordinator.Claim.Generation})
	testassert.NoErr(t, err)
	c := remote.Credential{ResourceKind: "integration", AuthorityExecutionID: coordinator.Claim.ExecutionID, ServerURL: h.http.URL, ClientID: "host-a", ProjectID: p.ID(), TaskID: grant.Integration.ID, ExecutionID: input.ExecutionID, Generation: grant.Integration.Generation, Token: grant.Token, RenewInterval: grant.RenewInterval, TTL: grant.TTL, RenewedAt: grant.Integration.RenewedAt, AgentPID: 4242}
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	return p, c
}
func TestWorkerRenewsIntegrationWithoutTaskObservationOrDelivery(t *testing.T) {
	h := newHarness(t)
	p, c := h.integration()
	h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
		return api.AgentObservation{Status: "alive"}
	}
	for range 3 {
		h.advance(16 * time.Second)
		live, err := h.pass(t.Context())
		testassert.False(t, err != nil || live != 1, "integration renewal: %d %v", live, err)
	}
	value, err := p.Integration(t.Context(), c.TaskID)
	testassert.False(t, err != nil || value.Status != api.ClaimActive || value.Revision != 1 || !value.RenewedAt.Equal(h.now()), "integration renew: %+v %v", value, err)
	testassert.False(t, len(h.lines) != 0 || len(h.stopped) != 0, "integration worker delivered a task message or stopped a live command")
}
func TestWorkerRemovesReleasedIntegrationWithoutStoppingCommand(t *testing.T) {
	h := newHarness(t)
	p, c := h.integration()
	observation, err := p.IntegrationObservation(t.Context(), c.TaskID)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(p.IntegrationAction(t.Context(), "release-command", c.TaskID, api.IntegrationCommand{Action: "release", ExpectedRevision: 1, ObservationTicket: observation.Ticket, Decision: "explicitly abandon before push"}, *c.Claim())))
	h.advance(16 * time.Second)
	live, _ := h.pass(t.Context())
	testassert.False(t, live != 0, "released integration remained live")
	all, err := remote.Credentials(h.home)
	testassert.False(t, err != nil || len(all) != 0 || len(h.stopped) != 0, "normal integration end: %+v %v", all, err)
}

// An integration revision conflict ends the command even though the server
// still shows the integration's generation: the members its claim froze
// changed under an unchanged lease.
func TestWorkerStopsIntegrationCommandOnRevisionConflict(t *testing.T) {
	h := newHarness(t)
	_, c := h.integration()
	h.http.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/integrations/"+c.TaskID+"/renew") {
			w.Header().Set("Content-Type", "application/json")
			w.WriteHeader(http.StatusConflict)
			_, _ = w.Write([]byte(`{"code":"revision_conflict","message":"integration member version or execution changed"}`))
			return
		}
		h.srv.Handler().ServeHTTP(w, r)
	})
	h.advance(16 * time.Second)
	live, _ := h.pass(t.Context())
	testassert.False(t, live != 0, "a revision conflict kept the integration command live")
	got := h.credential()
	testassert.False(t, !got.Lost || got.AuthorityExecutionID != c.AuthorityExecutionID || len(h.stopped) != 1 || h.stopped[0] != 4242, "revision conflict: %+v %v", got, h.stopped)
}

func TestWorkerEndsStoppedIntegrationWithoutLeaseWarningOrAgentStop(t *testing.T) {
	for _, released := range []bool{false, true} {
		t.Run(map[bool]string{false: "recorded", true: "released"}[released], func(t *testing.T) {
			h := newHarness(t)
			_, c := h.integration()
			var logs bytes.Buffer
			log := slog.New(slog.NewTextHandler(&logs, &slog.HandlerOptions{Level: slog.LevelDebug}))
			h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
				return api.AgentObservation{Status: "stopped", Reason: "process exited"}
			}
			if released {
				testassert.NoErr(t, remote.RemoveCredential(h.home, c))
			}
			testassert.False(t, h.loop.integrationWork(t.Context(), log, c), "ended command remained live")
			if !released {
				got := h.credential()
				testassert.False(t, !got.Lost || !strings.Contains(got.LostReason, "process exited") || !strings.HasPrefix(got.StopResult, "ended: "), "credential=%+v", got)
				h.loop.stopLost(t.Context(), log, got)
				testassert.False(t, !strings.Contains(logs.String(), "level=INFO") || !strings.Contains(logs.String(), "lease no longer renewed") || !strings.Contains(logs.String(), "process exited"), "logs=%s", &logs)
			}
			testassert.False(t, len(h.stopped) > 0 || strings.Contains(logs.String(), "level=WARN") || strings.Contains(logs.String(), "level=ERROR") || strings.Contains(logs.String(), "lost execution agent stopped"), "stopped=%v logs=%s", h.stopped, &logs)
		})
	}
}

// partition makes the server unreachable at its address; heal serves it there
// again, so stored credentials keep their server URL.
func (h *harness) partition() (heal func()) {
	addr := h.http.Listener.Addr().String()
	h.http.Close()
	return func() {
		l, err := net.Listen("tcp", addr)
		testassert.NoErr(h.t, err)
		h.http = &httptest.Server{Listener: l, Config: &http.Server{Handler: h.srv.Handler()}}
		h.http.Start()
	}
}

// groupClaimed claims a group lease for host-a and stores its credential.
func (h *harness) groupClaimed() remote.Credential { return h.groupClaimedAs("partition-coordinator") }

// groupClaimedAs is groupClaimed with the execution ID of the coordinator.
func (h *harness) groupClaimedAs(execution string) remote.Credential {
	c, _ := h.groupClaimedFor("20261117-partition-group", execution)
	return c
}

// groupClaimedFor claims the named group and returns the claim request, which
// a successor needs to take the lease over.
func (h *harness) groupClaimedFor(group, execution string) (remote.Credential, api.GroupClaim) {
	t := h.t
	project := h.project("host-a")
	task, err := project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: "partition-group", Title: "Partition group fixture", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- TASK_GROUP:", "- TASK_GROUP: "+group, 1)
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	task, err = project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	testassert.NoErr(t, testassert.ErrOf(project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	request := api.GroupClaim{BranchMode: "main-develop", ExecutionID: execution, Request: board.CoordinatorClaim{GroupID: group, Owner: "coordinator", Token: "public-label", Basis: "partition fixture", Members: []string{task.TaskID}}}
	grant, err := project.ClaimGroup(t.Context(), "", group, request, nil)
	testassert.NoErr(t, err)
	c := remote.Credential{ResourceKind: "group", ServerURL: h.http.URL, ClientID: "host-a", ProjectID: project.ID(), TaskID: group, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewInterval: grant.RenewInterval, TTL: grant.TTL, RenewedAt: grant.Claim.RenewedAt, AgentPID: 4242}
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	return c, request
}

// An outage longer than the lease TTL ends nothing: the credential stays live,
// the agent keeps running, and the lease is renewed at its generation once the
// server is back.
func TestWorkerKeepsEveryLeaseThroughAPartition(t *testing.T) {
	for name, setup := range map[string]func(*harness) remote.Credential{
		"task":        func(h *harness) remote.Credential { _, c := h.claimed("partition"); return c },
		"group":       func(h *harness) remote.Credential { return h.groupClaimed() },
		"integration": func(h *harness) remote.Credential { _, c := h.integration(); return c },
	} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			logs := &recording{}
			h.loop.o.Logger = slog.New(logs)
			h.loop.o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
				return api.AgentObservation{Status: "alive"}
			}
			c := setup(h)
			heal := h.partition()
			for _, wait := range []time.Duration{91 * time.Second, 30 * time.Second} {
				h.advance(wait)
				live, _ := h.pass(t.Context())
				testassert.False(t, live != 1, "a partition ended the credential")
			}
			got := h.credential()
			testassert.False(t, got.Lost || len(h.stopped) != 0, "a partition stopped the agent: %+v %v", got, h.stopped)
			heal()
			h.advance(16 * time.Second)
			if live, err := h.pass(t.Context()); err != nil || live != 1 {
				t.Fatalf("renewal after the partition: %d %v", live, err)
			}
			if got := h.credential(); got.Lost || got.Generation != c.Generation || !got.RenewedAt.Equal(h.now()) || len(h.stopped) != 0 {
				t.Fatalf("lease after the partition: %+v %v", got, h.stopped)
			}
			testassert.NotEq(t, len(logs.find(slog.LevelInfo, "renewal confirmed again")), 0, "the renewal after the partition was not logged as confirmed again")
			h.loop.mu.Lock()
			outages := len(h.loop.disconnected)
			h.loop.mu.Unlock()
			testassert.Eq(t, outages, 0, "the renewal after the partition left")
		})
	}
}

// A credential whose client cannot be built is retried, never lost.
func TestWorkerRetriesWhenItCannotCreateAClient(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("bad-client")
	c.ServerURL = "http://[::1"
	testassert.NoErr(t, remote.WriteCredential(h.home, c))
	h.advance(16 * time.Second)
	live, _ := h.pass(t.Context())
	testassert.False(t, live != 2, "a client that cannot be built ended a credential: %d", live)
	for _, got := range mustCredentials(t, h.home) {
		testassert.False(t, got.Lost || len(h.stopped) != 0, "a client that cannot be built stopped the agent: %+v %v", got, h.stopped)
	}
}

// A refusal is read against the server's view: while the view cannot be read,
// or still shows the credential's generation, the agent keeps running.
func TestWorkerKeepsTheAgentWhenARefusalProvesNothing(t *testing.T) {
	for name, failShow := range map[string]bool{"unreadable view": true, "same generation": false} {
		t.Run(name, func(t *testing.T) {
			h := newHarness(t)
			_, c := h.claimed("refusal")
			if failShow {
				h.http.Config.Handler = http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/tasks/"+c.TaskID) {
						http.Error(w, "unavailable", http.StatusServiceUnavailable)
						return
					}
					h.srv.Handler().ServeHTTP(w, r)
				})
			}
			c.Token = strings.Repeat("0", len(c.Token))
			forged := c
			forged.ExecutionID = "forged-execution"
			testassert.NoErr(t, remote.WriteCredential(h.home, forged))
			h.advance(16 * time.Second)
			live, _ := h.pass(t.Context())
			testassert.False(t, live != 2, "a refusal that proves nothing ended a credential: %d", live)
			for _, got := range mustCredentials(t, h.home) {
				testassert.False(t, got.Lost, "a refusal that proves nothing marked a credential lost: %+v", got)
			}
			testassert.Eq(t, len(h.stopped), 0, "a refusal that proves nothing stopped the agent")
		})
	}
}

func mustCredentials(t *testing.T, home string) []remote.Credential {
	t.Helper()
	all, err := remote.Credentials(home)
	testassert.NoErr(t, err)
	return all
}

// policyReads counts the policy reads of the worker and fails them while
// failing is set.
type policyReads struct {
	count   atomic.Int32
	failing atomic.Bool
}

func (r *policyReads) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, req *http.Request) {
		if req.Method == http.MethodGet && strings.HasSuffix(req.URL.Path, "/policy") && req.Header.Get(api.HeaderClientID) == "host-a" {
			r.count.Add(1)
			if r.failing.Load() {
				http.Error(w, "policy store unavailable", http.StatusInternalServerError)
				return
			}
		}
		next.ServeHTTP(w, req)
	})
}

// writeWorkerPolicy writes the next policy revision from another host.
func writeWorkerPolicy(t *testing.T, p *client.Project, mode string) api.ProjectPolicy {
	t.Helper()
	current, err := p.Policy(t.Context())
	testassert.NoErr(t, err)
	values := config.PolicyValuesOf(config.DefaultConfig())
	values.Git.BranchMode = mode
	raw := testkit.MarshalJSON(t, values)
	written, err := p.PutPolicy(t.Context(), client.NewKey(), api.PolicyWrite{ExpectedRevision: current.Revision, Values: raw})
	testassert.NoErr(t, err)
	return written
}

// policyAfter is workAfter followed by the step of the policy loop, which a
// harness drives by hand like the other loops.
func (h *harness) policyAfter(d time.Duration) {
	h.t.Helper()
	h.workAfter(d)
	h.loop.refreshPolicies(h.t.Context())
}

func cachedRevision(t *testing.T, h *harness, c remote.Credential) uint64 {
	t.Helper()
	return config.ReadPolicyCache(h.home, c.ServerURL, c.ProjectID).Snapshot.Revision
}

func TestWorkerRefreshesThePolicyCacheWhenARenewalNamesANewerVersion(t *testing.T) {
	reads := &policyReads{}
	h := newHarnessWrapped(t, 0, reads.wrap)
	_, c := h.claimed("worker-policy")
	h.policyAfter(15 * time.Second)
	if reads.count.Load() != 0 || config.ReadPolicyCache(h.home, c.ServerURL, c.ProjectID).Status != config.PolicyCacheMissing {
		t.Fatalf("an unset policy was read %d times", reads.count.Load())
	}
	other := h.project("host-b")
	written := writeWorkerPolicy(t, other, "main-only")
	h.policyAfter(15 * time.Second)
	cache := config.ReadPolicyCache(h.home, c.ServerURL, c.ProjectID)
	testassert.False(t, cache.Status != config.PolicyCacheSet || cache.Snapshot.Revision != written.Revision || cache.Snapshot.Epoch != written.Epoch || cache.Values.Git.BranchMode != "main-only", "cache after the renewal: %+v", cache)
	// A renewal that names the cached version reads nothing.
	h.policyAfter(15 * time.Second)
	testassert.Eq(t, reads.count.Load(), 1, "the worker read the policy")
}

func TestWorkerRefreshesAProjectOnceForSeveralCredentials(t *testing.T) {
	reads := &policyReads{}
	h := newHarnessWrapped(t, 0, reads.wrap)
	_, first := h.claimedAs("worker-policy-one", "exec-one")
	h.claimedAs("worker-policy-two", "exec-two")
	writeWorkerPolicy(t, h.project("host-b"), "main-only")
	h.policyAfter(15 * time.Second)
	testassert.Eq(t, reads.count.Load(), 1, "two leases of one project read the policy")
	testassert.Eq(t, cachedRevision(t, h, first), 1, "the cache was not refreshed")
}

func TestWorkerPolicyRefreshFailureIsOnlyAWarning(t *testing.T) {
	reads := &policyReads{}
	h := newHarnessWrapped(t, 0, reads.wrap)
	p, c := h.claimed("worker-policy-fail")
	sink := h.logs()
	writeWorkerPolicy(t, h.project("host-b"), "main-only")
	reads.failing.Store(true)
	h.policyAfter(15 * time.Second)
	warnings := sink.findAll("project policy refresh failed; retried at the next renewal")
	testassert.False(t, len(warnings) != 1 || warnings[0]["level"] != "WARN", "refresh failure log %v", warnings)
	testassert.Eq(t, cachedRevision(t, h, c), 0, "a failed read wrote the cache")
	// The lease stays renewed and the credential live.
	requireRenewedAt(t, p, h.credential(), h.now())
	testassert.False(t, h.credential().Lost, "a failed policy read marked the lease lost")
	// Within the same renewal nothing is read again; the next renewal retries.
	h.loop.refreshPolicies(t.Context())
	testassert.Eq(t, reads.count.Load(), 1, "the failed read was retried before the next renewal")
	reads.failing.Store(false)
	h.policyAfter(15 * time.Second)
	testassert.Eq(t, cachedRevision(t, h, c), 1, "the next renewal did not retry the refresh")
}

// A work step held in a slow terminal operation must not hold back the policy
// read that a renewal asked for.
func TestWorkerRefreshesThePolicyWhileTheWorkLoopIsBusy(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("worker-policy-busy")
	gate := newHookGate(t)
	o := h.workerOptions()
	o.Observe = func(context.Context, remote.Credential) api.AgentObservation {
		gate.hold()
		return api.AgentObservation{Status: "alive"}
	}
	h.advance(16 * time.Second)
	stop := serveWorker(t, o)
	defer stop()
	defer gate.let() // runs before stop: the worker cannot return from a held hook
	gate.waitEntered(t)
	written := writeWorkerPolicy(t, h.project("host-b"), "main-only")
	h.advance(16 * time.Second)
	deadline := time.Now().Add(waitCap)
	for cachedRevision(t, h, c) != written.Revision {
		testassert.False(t, time.Now().After(deadline), "the policy cache waited for the held work step")
		time.Sleep(10 * time.Millisecond)
	}
}

const (
	workerRecordReadTimeout       = 2 * time.Second
	workerRecordReadRetryInterval = 5 * time.Millisecond
)

func readRecord(t *testing.T, home string) remote.WorkerRecord {
	t.Helper()
	deadline := time.Now().Add(workerRecordReadTimeout)
	for {
		record, state, err := remote.ReadWorkerRecord(home)
		if err == nil && state == remote.WorkerRecordRecorded {
			return record
		}
		testassert.False(t, state != remote.WorkerRecordUnknown || err == nil || !time.Now().Before(deadline), "worker record: state %v, error %v", state, err)
		// Windows reads can hit a sharing violation during atomic replacement.
		// The writer retries replacement; the reader must retry too.
		time.Sleep(min(workerRecordReadRetryInterval, time.Until(deadline)))
	}
}

func TestServeWritesTheWorkerRecord(t *testing.T) {
	r := newRig(t)
	opts := r.options()
	opts.Version, opts.PID = func() string { return "v-record" }, func() int { return 777 }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, opts) }()
	// The start log follows the write of the record.
	waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
	record := readRecord(t, r.home)
	finish(t, done, cancel)
	want := remote.WorkerRecord{Schema: 1, Version: "v-record", PID: 777, Executable: r.exe, Handover: true, StartedAt: r.now().UTC()}
	testassert.DeepEq(t, record, want, "worker record")
	got := r.sink.find("worker started")
	testassert.False(t, got["version"] != "v-record" || got["pid"] != float64(777), "the start log names the injected version and pid: %v", got)
}

func TestWorkerRecordSaysWhetherTheWorkerHandsOver(t *testing.T) {
	for _, tc := range []struct {
		name       string
		executable func(*rig) (string, error)
		identity   func(string) (os.FileInfo, error)
		wantExe    func(*rig) string
	}{
		{"the file identity cannot be read",
			func(r *rig) (string, error) { return r.exe, nil },
			func(string) (os.FileInfo, error) { return nil, errors.New("no identity") },
			func(r *rig) string { return r.exe }},
		{"the executable cannot be read",
			func(*rig) (string, error) { return "", errors.New("no executable") },
			nil,
			func(*rig) string { return "" }},
	} {
		t.Run(tc.name, func(t *testing.T) {
			r := newRig(t)
			opts := r.options()
			opts.Executable = func() (string, error) { return tc.executable(r) }
			if tc.identity != nil {
				opts.Identity = tc.identity
			}
			ctx, cancel := context.WithCancel(t.Context())
			done := make(chan error, 1)
			go func() { done <- Serve(ctx, opts) }()
			waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
			record := readRecord(t, r.home)
			finish(t, done, cancel)
			testassert.False(t, record.Handover || record.Executable != tc.wantExe(r), "a worker that cannot watch its executable records handover=false and what it knows: %+v", record)
		})
	}
}

// A record that an earlier worker left names that worker's version and pid, so a
// worker that cannot publish its own removes it.
func TestFailedRecordWriteIsLoggedRemovesTheOldRecordAndTheWorkerRenews(t *testing.T) {
	r := newRig(t)
	r.claimed("record-fails")
	testassert.NoErr(t, remote.WriteWorkerRecord(r.home, remote.WorkerRecord{Version: "v-earlier", PID: 99, StartedAt: r.now()}))
	opts := r.options()
	opts.WriteRecord = func(string, remote.WorkerRecord) error { return errors.New("no space left on device") }
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- Serve(ctx, opts) }()
	waitFor(t, "the worker start", func() bool { return r.sink.find("worker started") != nil })
	got := r.sink.find("worker record could not be written")
	testassert.False(t, got == nil || got["level"] != "ERROR", "a failed write of the record is an ERROR in the log: %v", got)
	_, state, err := remote.ReadWorkerRecord(r.home)
	testassert.False(t, state != remote.WorkerRecordMissing || err != nil, "the record of the earlier worker is gone: state %v, error %v", state, err)
	r.expectRenewal()
	finish(t, done, cancel)
}

// kander worker binds the language of its configuration, so the observation
// texts it stores do not follow the locale of the process.
func TestRunBindsTheConfiguredLanguage(t *testing.T) {
	// The project overlay is read from the working directory.
	t.Chdir(t.TempDir())
	t.Setenv(config.EnvConfig, filepath.Join(t.TempDir(), "config.json"))
	t.Setenv(config.EnvLang, "")
	t.Setenv(config.EnvLangCLI, "")
	t.Setenv("LC_ALL", "en_US.UTF-8")
	t.Cleanup(func() { config.BindConfigLanguage(nil) })
	cfg := config.DefaultConfig()
	cfg.Language = "ja"
	cfg.WelcomeComplete = true
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	home := t.TempDir()
	t.Setenv(remote.EnvClientHome, home)
	// A held lock makes run return as soon as it has bound the language.
	file, err := fs.OpenLockFile(home, filepath.Join(home, remote.WorkerLockName))
	testassert.NoErr(t, err)
	defer file.Close()
	lock, err := fs.LockExclusive(file)
	testassert.NoErr(t, err)
	defer lock.Unlock()
	testassert.Eq(t, run(), 0, "run exits 0 when another worker holds the lock")
	testassert.Eq(t, config.ResolveLanguage(), "ja", "language")
}

func TestHandoverReplacesTheWorkerRecord(t *testing.T) {
	r := newRig(t)
	r.claimed("record-handover")
	first, second := r.options(), r.options()
	first.Version, first.PID = func() string { return "v1" }, func() int { return 111 }
	second.Version, second.PID = func() string { return "v2" }, func() int { return 222 }
	started := r.now()
	secondDone := make(chan error, 1)
	secondCtx, stopSecond := context.WithCancel(t.Context())
	first.Spawn = func(string, string) (Successor, error) {
		// The new worker starts later than the old one.
		r.advance(time.Hour)
		go func() { secondDone <- Serve(secondCtx, second) }()
		return &fakeSuccessor{pid: 222}, nil
	}
	ctx, cancel := context.WithCancel(t.Context())
	defer cancel()
	firstDone := make(chan error, 1)
	go func() { firstDone <- Serve(ctx, first) }()
	waitFor(t, "the first worker record", func() bool {
		record, state, _ := remote.ReadWorkerRecord(r.home)
		return state == remote.WorkerRecordRecorded && record.Version == "v1"
	})
	if record := readRecord(t, r.home); record.PID != 111 || !record.StartedAt.Equal(started.UTC()) {
		t.Fatalf("the first worker records itself: %+v", record)
	}
	r.writeExecutable("v2")
	select {
	case err := <-firstDone:
		testassert.NoErr(t, err, "a handover ends Serve with nil")
	case <-time.After(5 * time.Second):
		t.Fatal("the worker did not hand over")
	}
	waitFor(t, "the record of the new worker", func() bool {
		record, state, _ := remote.ReadWorkerRecord(r.home)
		return state == remote.WorkerRecordRecorded && record.Version == "v2"
	})
	record := readRecord(t, r.home)
	testassert.False(t, record.PID != 222 || !record.StartedAt.Equal(started.Add(time.Hour).UTC()), "the record is the new worker's: %+v", record)
	finish(t, secondDone, stopSecond)
}

// marked reports whether a lease is marked lost and not stopped yet.
func (w *loop) marked() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return len(w.lostMarks) > 0
}

func TestScheduleRefusals(t *testing.T) {
	last := reclaimRoundBudget - remote.TaskWorktreeTimeout
	testassert.False(t, !admitReclaimCard(false, last) || admitReclaimCard(false, last+1) || admitReclaimCard(true, 0), "reclaim failed its cancellation or full-budget boundary")
	for _, event := range []workerschedule.Event{
		workerschedule.StartLoop{Enabled: true, Running: true},
		workerschedule.Reclaim{Terminal: true, Cancelled: true},
		workerschedule.Reclaim{},
		workerschedule.QuietWait{Executor: true, Unconfirmed: true},
		workerschedule.EndLease{Stopped: true},
		workerschedule.EndLease{Integration: true},
		workerschedule.EnterOutage{Observed: true},
		workerschedule.MoveProbe{},
		workerschedule.AllowRenewal{FailedHere: true, Due: true, Selected: true},
		workerschedule.ClearMarks{Renewing: true},
		workerschedule.ClearMarks{Marked: true},
	} {
		testassert.CheckFalse(t, scheduleAllows(event), "allowed %#v", event)
	}
}

func TestScheduleProbeSaturation(t *testing.T) {
	var previous time.Duration
	for _, want := range []time.Duration{30, 60, 120, 240, 300, 300} {
		delay, ok := nextProbeDelay(previous, 5*time.Minute, true)
		testassert.False(t, !ok || delay != want*time.Second, "after %s got %s, %v", previous, delay, ok)
		previous = delay
	}
	for _, limit := range []time.Duration{time.Millisecond, 30*time.Second + 1} {
		d, ok := nextProbeDelay(30*time.Second, limit, true)
		testassert.False(t, !ok || d != limit, "expected exact cap %s, got %s", limit, d)
	}
	if d, ok := nextProbeDelay(previous, 5*time.Minute, false); !ok || d != 0 {
		t.Fatal("delay carried into normal renewal interval")
	}
}

func TestHandoverCannotReleaseEarlyOrResumeWithoutLock(t *testing.T) {
	flow := handoverFlow{state: workerhandover.Initial(workerhandover.Params{})}
	rejected := func(e workerhandover.Event) {
		t.Helper()
		before := flow.state
		err := flow.apply(handoverStep{e, func() { t.Fatalf("ran rejected effect %T", e) }})
		testassert.False(t, err == nil || flow.state != before, "did not refuse %T", e)
	}
	rejected(workerhandover.DrainRenewals{Idle: true, ProbePassed: true})
	rejected(workerhandover.ReleaseLock{})
	flow.state.Phase = workerhandover.HandoverPhaseReleased
	rejected(workerhandover.RetakeLock{})
	rejected(workerhandover.StartLog{})
	rejected(workerhandover.StartRenewals{})
}

func TestAnswerSettlementMustPassBothKernels(t *testing.T) {
	w := new(loop)
	for _, rechecked := range []bool{false, true} {
		a := &answerAttempt{kind: answerRejection, request: "r", srvState: workerdelivery.SrvStateOpen, rechecked: rechecked}
		if rechecked {
			a.srvState = workerdelivery.SrvStateReserved
		}
		table := &replayTable{attempts: []*answerAttempt{a}}
		c := remote.Credential{}
		slot := projectReplaySlot(table, a.request, a.kind, false, false, workeranswerreplay.SrvViewActiveNote)
		invalid := slot
		invalid.Attempt = workeranswerreplay.AttemptSlotNone
		before := a.srvState
		testassert.False(t, w.settleAnswer(t.Context(), nil, c, table, a, invalid) || a.srvState != before, "empty slot advanced delivery")
		c.Delivered = []string{"r"}
		testassert.False(t, w.settleAnswer(t.Context(), nil, c, table, a, slot) || a.srvState != before || table.pending(a.request, a.kind) != a, "rejected transition changed the replay or delivery state")
		c.Delivered = nil
		testassert.False(t, !w.settleAnswer(t.Context(), nil, c, table, a, slot) || a.srvState != workerdelivery.SrvStateRejected, "rejection not committed, rechecked=%t", rechecked)
	}
}

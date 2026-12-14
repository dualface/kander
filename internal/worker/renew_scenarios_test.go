package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"net/http"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/testassert"
)

// A real handler waits beyond a short injected client deadline for P while
// Q keeps renewing on the same server and fake service clock for ten minutes.
func TestBlockedProjectDoesNotDelayOtherProjectRenewals(t *testing.T) {
	var blocked atomic.Bool
	var projectP atomic.Value
	projectP.Store("")
	h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := isRenewal(r); ok && blocked.Load() && strings.Contains(r.URL.Path, "/projects/"+projectP.Load().(string)+"/") {
				<-r.Context().Done()
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	p, c := h.claimed("blocked-p")
	projectP.Store(p.ID())
	cl, err := client.New(h.http.URL, "host-a")
	testassert.NoErr(t, err)
	q, err := cl.Register(t.Context(), "other", "")
	testassert.NoErr(t, err)
	project := cl.Project(q.ID)
	var healthy []remote.Credential
	for i := range 2 {
		task, err := project.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: fmt.Sprintf("healthy-%d", i), Title: "Healthy project", Language: "en"})
		testassert.NoErr(t, err)
		text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
		text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
		text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
		text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\nSELF_REVIEW: PASS\n", 1)
		task, err = project.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
		testassert.NoErr(t, err)
		testassert.NoErr(t, testassert.ErrOf(project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
		grant, err := project.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "host-a", ExecutionID: fmt.Sprintf("healthy-%d", i), Owner: "codex"})
		testassert.NoErr(t, err)
		credential := remote.Credential{ServerURL: h.http.URL, ClientID: "host-a", ProjectID: q.ID, TaskID: task.TaskID, ExecutionID: grant.Claim.ExecutionID, Generation: grant.Claim.Generation, Token: grant.Token, RenewedAt: grant.Claim.RenewedAt, RenewInterval: grant.RenewInterval, TTL: grant.TTL}
		credential.RenewedAt = credential.RenewedAt.Add(5 * time.Second)
		testassert.NoErr(t, remote.WriteCredential(h.home, credential))
		healthy = append(healthy, credential)
	}
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	// Keep the production renewal interval and TTL. Only the HTTP wait is short.
	client.SetDefaultTransport(deadlineTransport{project: p.ID()})
	t.Cleanup(func() { client.SetDefaultTransport(nil) })
	clear(h.loop.clients)
	// Offset P so some rounds contain only its timeouts and enter a short
	// outage; Q's later response must immediately remove that gate.
	blocked.Store(true)
	// Include the instant ten minutes after the first start WARN, when a
	// new start becomes eligible but its paired recovery is outside the window.
	for range 615 {
		h.advance(time.Second)
		h.pass(t.Context())
		for _, got := range mustCredentials(t, h.home) {
			for _, want := range healthy {
				testassert.False(t, keyOf(got) == keyOf(want) && h.now().Sub(got.RenewedAt) > 15*time.Second+time.Second, "healthy project missed renewal interval")
			}
			testassert.False(t, h.now().Sub(got.RenewedAt) > api.DefaultTTL && got.ProjectID == q.ID, "healthy lease lapsed")
		}
		assertLeasesKept(t, h)
	}
	n := len(logs.find(slog.LevelWarn, "renewal server unreachable; renewals back off")) + len(logs.find(slog.LevelWarn, "renewal server still unreachable")) + len(logs.find(slog.LevelInfo, "renewal server answers again"))
	testassert.False(t, n > 3, "flapping project flooded server log: %d", n)
	// The new start at the ten-minute boundary reports muted episodes.
	starts := logs.find(slog.LevelWarn, "renewal server unreachable; renewals back off")
	v, ok := attr(starts[len(starts)-1], "muted_episodes")
	if !ok || v.Int64() == 0 {
		t.Fatalf("muted episodes not reported: starts=%d state=%+v logs=%v", len(starts), h.loop.serverLogs[c.ServerURL], logs.find(slog.LevelInfo, "renewal server answers again"))
	}
	blocked.Store(false)
	h.advance(15 * time.Second)
	h.pass(t.Context())
	assertLeasesKept(t, h)
}

type deadlineTransport struct{ project string }

func (d deadlineTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, ok := isRenewal(r); !ok || !strings.Contains(r.URL.Path, "/projects/"+d.project+"/") {
		return http.DefaultTransport.RoundTrip(r)
	}
	ctx, cancel := context.WithTimeout(r.Context(), 20*time.Millisecond)
	response, err := http.DefaultTransport.RoundTrip(r.Clone(ctx))
	if err != nil {
		cancel()
		return response, err
	}
	response.Body = &cancelResponseBody{ReadCloser: response.Body, cancel: cancel}
	return response, nil
}

type cancelResponseBody struct {
	io.ReadCloser
	cancel context.CancelFunc
}

func (b *cancelResponseBody) Close() error { defer b.cancel(); return b.ReadCloser.Close() }

// refusalDelay is the time the server takes to refuse the forged renewal.
const refusalDelay = 4 * time.Second

// A refusal that proves nothing while the server still shows the credential's
// generation is retried once per renewal interval, like an outage: it
// registers a disconnect record, logs a warning, and never marks the
// credential lost or stops the agent.
func TestRefusalThatProvesNothingWaitsARenewalInterval(t *testing.T) {
	var mu sync.Mutex
	renewals := map[string]int{}
	count := func(token string) int {
		mu.Lock()
		defer mu.Unlock()
		return renewals[token]
	}
	var clock atomic.Pointer[harness]
	h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if _, ok := isRenewal(r); ok {
				token := r.Header.Get(api.HeaderClaimToken)
				mu.Lock()
				renewals[token]++
				mu.Unlock()
				if strings.Trim(token, "0") == "" {
					// The refusal takes time: the wait must start when it comes.
					clock.Load().advance(refusalDelay)
				}
			}
			next.ServeHTTP(w, r)
		})
	})
	clock.Store(h)
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)

	_, c := h.claimed("refusal-backoff")
	forged := c
	forged.Token = strings.Repeat("0", len(c.Token))
	forged.ExecutionID = "forged-execution"
	testassert.NoErr(t, remote.WriteCredential(h.home, forged))
	interval := renewInterval(c)
	tick := time.Second

	h.advance(interval + tick)
	live, err := h.pass(t.Context())
	testassert.False(t, err != nil || live != 2, "the refusal pass: %d %v", live, err)
	testassert.Eq(t, count(forged.Token), 1, "the forged credential was renewed")
	h.loop.mu.Lock()
	_, recorded := h.loop.disconnected[keyOf(forged)]
	h.loop.mu.Unlock()
	testassert.CheckTrue(t, recorded, "the refusal registered no disconnect record for the forged credential")

	// Every tick before the next interval is over, counted from the refusal,
	// leaves the credential alone.
	for elapsed := tick; elapsed < interval; elapsed += tick {
		h.advance(tick)
		testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
		got := count(forged.Token)
		testassert.False(t, got != 1, "the forged credential was renewed again %v after the refusal, before the interval %v: %d renewals", elapsed, interval, got)
	}
	h.advance(tick)
	testassert.NoErr(t, testassert.ErrOf(h.pass(t.Context())))
	testassert.Eq(t, count(forged.Token), 2, "the forged credential was renewed")

	warnings := logs.find(slog.LevelWarn, "renewal failed; retrying")
	found := false
	for _, rec := range warnings {
		if v, ok := attr(rec, "error"); ok && strings.Contains(v.String(), api.ClaimActive) {
			found = true
		}
	}
	testassert.True(t, found, "no warning names the status the server still shows: %d warnings", len(warnings))
	for _, msg := range logs.errors() {
		testassert.NotEq(t, msg, "renewal refused while the server still shows this generation; retrying", "the refusal was logged as an error")
	}
	for _, got := range mustCredentials(t, h.home) {
		testassert.False(t, got.Lost, "the refusal marked a credential lost: %+v", got)
	}
	testassert.False(t, len(mustCredentials(t, h.home)) != 2 || len(h.stopped) != 0, "the refusal removed a credential or stopped the agent: %v", h.stopped)
}

// handoverRig sets up a worker that is about to hand over: the executable is
// replaced, the probe passes, and the start of the successor fails.
type handoverRig struct {
	*rig
	w      *loop
	lock   *workerLock
	self   *handover
	opened *renewals
	clock  *heldClock
	onStop atomic.Pointer[func(pid int)]
	// failScans makes every scan of the credentials of the worker fail.
	failScans atomic.Bool
}

// heldClock is the clock of the worker in a handoverRig. It follows the clock
// of the harness, unless it is held: then the worker sees no time pass while a
// test moves the clock of the server, so it cannot renew a lease the test is
// about to take over.
type heldClock struct {
	mu   sync.Mutex
	h    *harness
	held bool
	at   time.Time
}

func (c *heldClock) now() time.Time {
	c.mu.Lock()
	defer c.mu.Unlock()
	if c.held {
		return c.at
	}
	return c.h.now()
}

func (c *heldClock) hold() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held, c.at = true, c.h.now()
}

func (c *heldClock) resume() {
	c.mu.Lock()
	defer c.mu.Unlock()
	c.held = false
}

func newHandoverRig(t *testing.T, h *harness) *handoverRig {
	t.Helper()
	r := newRigOn(t, h)
	o := r.options()
	o.Tick = 10 * time.Millisecond
	clock := &heldClock{h: h}
	o.Now = clock.now
	hr := &handoverRig{rig: r, clock: clock}
	record := h.workerOptions().Stop
	o.Stop = func(pid int) error {
		if hook := hr.onStop.Load(); hook != nil {
			(*hook)(pid)
		}
		return record(pid)
	}
	w := newLoop(o)
	w.scan = func(home string) ([]remote.Credential, error) {
		if hr.failScans.Load() {
			return nil, errors.New("credentials cannot be read in this test")
		}
		return remote.Credentials(home)
	}
	lock := &workerLock{home: r.home}
	testassert.NoErr(t, lock.acquire(t.Context()))
	t.Cleanup(lock.release)
	self, err := newHandover(o)
	testassert.NoErr(t, err)
	w.startRenewals(t.Context())
	t.Cleanup(w.stopRenewals)
	r.writeExecutable("v2")
	hr.w, hr.lock, hr.self, hr.opened = w, lock, self, w.renewing
	return hr
}

func (r *handoverRig) handover(t *testing.T) handoverResult {
	t.Helper()
	result, err := r.w.tryHandover(t.Context(), r.self, r.lock)
	testassert.NoErr(t, err)
	return result
}

func (r *handoverRig) exited() bool {
	select {
	case <-r.opened.done:
		return true
	default:
		return false
	}
}

func TestHandoverStopsRenewalsBeforeTheLockIsReleased(t *testing.T) {
	r := newHandoverRig(t, newHarness(t))
	var exitedAtSpawn, freeAtSpawn bool
	r.spawn = func(home, _ string) (Successor, error) {
		held, err := remote.WorkerHeld(home)
		exitedAtSpawn, freeAtSpawn = r.exited(), err == nil && !held
		return nil, errors.New("no successor in this test")
	}
	r.handover(t)
	testassert.False(t, !exitedAtSpawn || !freeAtSpawn, "at the start of the successor the renewal loop must have exited and the lock be free: exited=%v free=%v", exitedAtSpawn, freeAtSpawn)
}

func TestFailedHandoverResumesRenewals(t *testing.T) {
	r := newHandoverRig(t, newHarness(t))
	_, c := r.claimed("resumes")
	testassert.Eq(t, r.handover(t), handoverNone, "a failed handover keeps serving")
	testassert.True(t, r.exited(), "the renewal loop of the failed handover must have been replaced")
	r.advance(16 * time.Second)
	waitFor(t, "a renewal after the failed handover", func() bool { return r.credentialOf(c).RenewedAt.Equal(r.now()) })
}

// The probe of a replaced binary takes up to ten seconds; the leases are not
// left unrenewed meanwhile.
func TestRenewalsContinueDuringTheHandoverProbe(t *testing.T) {
	events, wrap := renewalEvents()
	h := newHarnessWrapped(t, 0, wrap)
	r := newHandoverRig(t, h)
	_, c := r.claimed("probe-renews")
	var renewedDuringProbe bool
	r.probe = func() error {
		r.advance(16 * time.Second)
		select {
		case resource := <-events:
			renewedDuringProbe = resource == c.TaskID
		case <-time.After(waitCap):
		}
		return nil
	}
	r.spawn = func(string, string) (Successor, error) { return nil, errors.New("no successor in this test") }
	r.handover(t)
	testassert.True(t, renewedDuringProbe, "no renewal reached the server while the probe ran")
}

// takeOverWhileHeld lets the server lapse and hands the tasks to host-b while
// the worker still sees the old time, then lets the worker see the new time.
// The worker finds each lease lost at its next renewal.
func (r *handoverRig) takeOverWhileHeld(cs ...remote.Credential) {
	r.clock.hold()
	r.advance(100 * time.Second)
	for _, c := range cs {
		r.takeOver(c)
	}
	r.clock.resume()
}

// A lease lost while the probe of a replaced binary runs is stopped before the
// renewals pause for the handover.
func TestLostMarkDuringTheProbeIsStoppedBeforeTheHandover(t *testing.T) {
	h := newHarness(t)
	r := newHandoverRig(t, h)
	_, c := r.claimed("probe-lost")
	r.probe = func() error {
		r.takeOverWhileHeld(c)
		waitFor(t, "the renewal loop to mark the lease lost", r.w.marked)
		return nil
	}
	var stoppedAtSpawn int
	r.spawn = func(string, string) (Successor, error) {
		stoppedAtSpawn = len(r.stoppedPIDs())
		return nil, errors.New("no successor in this test")
	}
	r.handover(t)
	testassert.Eq(t, stoppedAtSpawn, 1, "the agent must be stopped before the successor starts")
}

// A lease marked lost while the handover stops another agent is stopped before
// the lock is released, not left for the new worker or the next round. The
// renewals run until no mark is left, so a third lease is still renewed while
// the stops go on.
func TestLostMarkDuringAStopIsStoppedBeforeTheLockIsReleased(t *testing.T) {
	var holdFirstB sync.Once
	gateB := newHookGate(t)
	// The server waits for a held request when it closes, before the cleanup of
	// the gate runs.
	defer gateB.let()
	h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if resource, ok := isRenewal(r); ok && strings.Contains(resource, "b-second") {
				holdFirstB.Do(gateB.hold)
			}
			next.ServeHTTP(w, r)
		})
	})
	r := newHandoverRig(t, h)
	_, a := r.claimedAs("a-first", "exec-a")
	_, b := r.claimedAs("b-second", "exec-b")
	_, c := r.claimedAs("c-third", "exec-c")
	stopA, stopB := newHookGate(t), newHookGate(t)
	var stops atomic.Int32
	hook := func(int) {
		// The first stop is the one of a: b is marked while it is in progress.
		if stops.Add(1) == 1 {
			stopA.hold()
		} else {
			stopB.hold()
		}
	}
	r.onStop.Store(&hook)
	r.probe = func() error {
		r.takeOverWhileHeld(a, b)
		waitFor(t, "the renewal loop to mark a lost", r.w.marked)
		return nil
	}
	var stoppedAtSpawn int
	r.spawn = func(string, string) (Successor, error) {
		stoppedAtSpawn = len(r.stoppedPIDs())
		return nil, errors.New("no successor in this test")
	}
	wait := background(t, func() { r.handover(t) })
	stopA.waitEntered(t)
	// The renewal of b has been held at the server since the probe; it gets the
	// answer now, while the stop of a is in progress.
	gateB.let()
	waitFor(t, "the renewal loop to mark b lost", func() bool {
		r.w.mu.Lock()
		defer r.w.mu.Unlock()
		_, marked := r.w.lostMarks[keyOf(b)]
		return marked
	})
	stopA.let()
	stopB.waitEntered(t)
	// The stop of b is in progress and the renewals have not been paused: the
	// third lease is renewed meanwhile.
	r.advance(16 * time.Second)
	waitFor(t, "the renewal of the third lease during the stop of b", func() bool { return r.credentialOf(c).RenewedAt.Equal(r.now()) })
	stopB.let()
	wait()
	testassert.Eq(t, stoppedAtSpawn, 2, "both agents must be stopped before the successor starts")
}

// A lease that is marked lost and cannot be stopped yet postpones the handover:
// the worker keeps the lock and the renewals, and hands over at a later tick.
func TestHandoverWaitsForALostLeaseItCannotStopYet(t *testing.T) {
	h := newHarness(t)
	r := newHandoverRig(t, h)
	_, c := r.claimed("unreadable")
	var spawns atomic.Int32
	r.spawn = func(string, string) (Successor, error) {
		spawns.Add(1)
		return nil, errors.New("no successor in this test")
	}
	r.probe = func() error {
		r.takeOverWhileHeld(c)
		waitFor(t, "the renewal loop to mark the lease lost", r.w.marked)
		r.failScans.Store(true)
		return nil
	}
	if got := r.handover(t); got != handoverNone || spawns.Load() != 0 {
		t.Fatalf("the handover must wait while a lost lease cannot be stopped: result %v, %d starts", got, spawns.Load())
	}
	r.w.mu.Lock()
	renewing := r.w.renewing != nil
	r.w.mu.Unlock()
	if !renewing || len(r.stoppedPIDs()) != 0 {
		t.Fatalf("the renewals must run and nothing is stopped yet: renewing=%v stopped=%v", renewing, r.stoppedPIDs())
	}
	r.failScans.Store(false)
	r.probe = func() error { return nil }
	r.handover(t)
	if spawns.Load() != 1 || len(r.stoppedPIDs()) != 1 {
		t.Fatalf("with the credentials readable the agent is stopped and the successor started: %d starts, stopped %v", spawns.Load(), r.stoppedPIDs())
	}
}

func assertLeasesKept(t *testing.T, h *harness) {
	t.Helper()
	for _, c := range mustCredentials(t, h.home) {
		testassert.False(t, c.Lost, "transport failure marked lease lost")
	}
	testassert.Eq(t, len(h.stoppedPIDs()), 0, "transport failure stopped agent")
}

// Long partitions use one probe, bounded requests and bounded warnings, then
// renew all original generations within the next probe and renewal interval.
func TestRenewalHourPartitionBackoffAndRecovery(t *testing.T) {
	h := newHarness(t)
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	for i := range 3 {
		h.claimed(fmt.Sprintf("hour-%d", i))
	}
	originals := mustCredentials(t, h.home)
	var calls atomic.Int64
	client.SetDefaultTransport(countRenewalsTransport{calls: &calls})
	t.Cleanup(func() { client.SetDefaultTransport(nil) })
	heal := h.partition()
	h.advance(15 * time.Second)
	start := h.now()
	attempts := 0
	var lastAttempt time.Time
	var gaps []time.Duration
	for elapsed := time.Duration(0); elapsed <= time.Hour; elapsed += time.Second {
		h.loop.renewRound(t.Context())
		s := h.loop.servers[h.http.URL]
		testassert.NotNil(t, s, "all transport failures did not enter outage")
		actual := int(calls.Load())
		if actual > attempts {
			testassert.False(t, attempts > 0 && actual-attempts != 1, "more than one failed credential probed")
			if !lastAttempt.IsZero() {
				gaps = append(gaps, h.now().Sub(lastAttempt))
			}
			lastAttempt = h.now()
			attempts = actual
		}
		testassert.False(t, elapsed == 60*time.Second && attempts < 5, "short outage weakened renewal pace: %d", attempts)
		assertLeasesKept(t, h)
		h.advance(time.Second)
	}
	testassert.False(t, attempts > 30, "hour used %d requests", attempts)
	for _, gap := range []time.Duration{30 * time.Second, time.Minute, 2 * time.Minute, 4 * time.Minute, 5 * time.Minute} {
		found := false
		for _, got := range gaps {
			if got == gap {
				found = true
			}
		}
		testassert.True(t, found, "missing backoff gap %v in %v", gap, gaps)
	}
	warn := len(logs.find(slog.LevelWarn, "renewal server unreachable; renewals back off")) + len(logs.find(slog.LevelWarn, "renewal server still unreachable"))
	testassert.False(t, warn > 7 || len(logs.find(slog.LevelWarn, "renewal failed; retrying")) != 0, "outage warnings: %d", warn)
	heal()
	recovered := h.now()
	// No new credential answers during this recovery: only a scheduled
	// probe can end the outage and release the other original generations.
	for elapsed := time.Duration(0); elapsed <= 5*time.Minute+15*time.Second; elapsed += time.Second {
		h.loop.renewRound(t.Context())
		h.advance(time.Second)
	}
	for _, c := range mustCredentials(t, h.home) {
		if c.RenewedAt.Before(recovered) {
			t.Fatalf("credential failed to recover after %v", h.now().Sub(start))
		}
		for _, old := range originals {
			testassert.False(t, keyOf(old) == keyOf(c) && old.Generation != c.Generation, "recovery changed generation")
		}
	}
	testassert.False(t, len(h.loop.servers) != 0 || len(logs.find(slog.LevelInfo, "renewal server answers again")) != 1, "outage did not end once")
	assertLeasesKept(t, h)
}

func TestRenewalRoundWithAnyAnswerStaysReachable(t *testing.T) {
	var broken atomic.Bool
	h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if broken.Load() && strings.Contains(r.URL.Path, "partial-broken") {
				conn, _, err := w.(http.Hijacker).Hijack()
				if err == nil {
					conn.Close()
				}
				return
			}
			next.ServeHTTP(w, r)
		})
	})
	h.claimed("partial-broken")
	h.claimed("partial-good")
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	broken.Store(true)
	h.advance(15 * time.Second)
	h.loop.renewRound(t.Context())
	testassert.Eq(t, len(h.loop.servers), 0, "mixed round entered outage")
	testassert.Eq(t, len(logs.find(slog.LevelWarn, "renewal failed; retrying")), 1, "partial transport failure needs credential warning")
	assertLeasesKept(t, h)
}

// A server response releases the gate before a slower peer call finishes.
func TestRenewalAnswerImmediatelyEndsExistingOutage(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("answer")
	h.loop.recordRenewalResults(h.now(), []remote.Credential{c}, []renewalResult{{credential: c, kind: renewalTransport, err: errors.New("partition")}})
	testassert.Eq(t, len(h.loop.servers), 1, "no outage")
	h.loop.renewOne(t.Context(), c)
	testassert.Eq(t, len(h.loop.servers), 0, "answer did not immediately remove outage")
}

func TestRenewalOutageEndsWhenCredentialsDeleted(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("deleted")
	logs := &recording{}
	h.loop.o.Logger = slog.New(logs)
	h.partition()
	h.advance(15 * time.Second)
	h.pass(t.Context())
	testassert.NoErr(t, remote.RemoveCredential(h.home, c))
	h.pass(t.Context())
	testassert.False(t, len(h.loop.servers) != 0 || len(logs.find(slog.LevelInfo, "renewal outage ended: no credentials left")) != 1, "deleted credentials kept outage")
	h.advance(time.Hour)
	h.pass(t.Context())
	testassert.Eq(t, len(logs.find(slog.LevelWarn, "renewal server still unreachable")), 0, "removed server kept summaries")
}

func TestRenewalOutagePairedLogs(t *testing.T) {
	for _, longMuted := range []bool{false, true} {
		t.Run(fmt.Sprint(longMuted), func(t *testing.T) {
			h := newHarness(t)
			_, c := h.claimed("episodes")
			logs := &recording{}
			h.loop.o.Logger = slog.New(logs)
			fail := func() {
				h.loop.recordRenewalResults(h.now(), []remote.Credential{c}, []renewalResult{{credential: c, kind: renewalTransport, err: errors.New("partition")}})
			}
			fail()
			h.advance(time.Minute)
			h.loop.serverAnswered(c.ServerURL, h.now())
			if longMuted {
				fail()
				h.advance(api.DefaultTTL)
				fail()
				starts := logs.find(slog.LevelWarn, "renewal server unreachable; renewals back off")
				testassert.Eq(t, len(starts), 2, "muted long episode got no late start")
				late, ok := attr(starts[1], "late")
				testassert.False(t, !ok || !late.Bool(), "missing late marker")
			} else {
				h.advance(9*time.Minute + 30*time.Second)
				fail()
				h.advance(12 * time.Second)
			}
			h.loop.serverAnswered(c.ServerURL, h.now())
			testassert.Eq(t, len(logs.find(slog.LevelInfo, "renewal server answers again")), 2, "start/recovery logs not paired")
			h.advance(time.Hour)
			h.loop.recordRenewalResults(h.now(), []remote.Credential{c}, nil)
			testassert.Eq(t, len(logs.find(slog.LevelWarn, "renewal server still unreachable")), 0, "summary after recovery")
		})
	}
}

func TestCredentialFailuresKeepPaceAndSummarize(t *testing.T) {
	for _, mode := range []string{"active", "lapsed", "not_ready", "502", "504", "malformed"} {
		t.Run(mode, func(t *testing.T) {
			var failing atomic.Bool
			var attempts atomic.Int64
			h := newHarnessWrapped(t, 0, func(next http.Handler) http.Handler {
				return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
					if _, ok := isRenewal(r); ok && failing.Load() {
						attempts.Add(1)
						switch mode {
						case "active", "lapsed":
							w.Header().Set("Content-Type", "application/json")
							w.WriteHeader(http.StatusConflict)
							fmt.Fprint(w, `{"code":"lease_invalid","message":"refused"}`)
						case "malformed":
							fmt.Fprint(w, `{"bad`)
						default:
							status := http.StatusServiceUnavailable
							if mode == "502" {
								status = 502
							}
							if mode == "504" {
								status = 504
							}
							w.WriteHeader(status)
							fmt.Fprint(w, `{"code":"not_ready","message":"wait"}`)
						}
						return
					}
					next.ServeHTTP(w, r)
				})
			})
			h.claimed("retry-" + strings.ReplaceAll(mode, "_", "-"))
			if mode == "lapsed" {
				h.advance(2 * time.Minute)
			}
			failing.Store(true)
			logs := &recording{}
			h.loop.o.Logger = slog.New(logs)
			for range 41 {
				h.advance(15 * time.Second)
				h.loop.renewRound(t.Context())
			}
			testassert.Eq(t, attempts.Load(), 41, "retry pace changed")
			testassert.Eq(t, len(h.loop.servers), 0, "HTTP response counted as unreachable")
			warn := len(logs.find(slog.LevelWarn, "renewal failed; retrying")) + len(logs.find(slog.LevelWarn, "renewal still failing"))
			testassert.Eq(t, warn, 2, "ten minute warnings")
			failing.Store(false)
			h.advance(15 * time.Second)
			h.pass(t.Context())
			testassert.Eq(t, len(logs.find(slog.LevelInfo, "renewal confirmed again")), 1, "confirmation missing")
			assertLeasesKept(t, h)
		})
	}
}

// The same classifier is used by the real heartbeat loop, with no sleeps in
// this test: one hour of transport failures produces only bounded summaries.
func TestHeartbeatFailureTransitionsAndSummary(t *testing.T) {
	logs := &recording{}
	log := slog.New(logs)
	var f heartbeatFailures
	now := time.Date(2026, 12, 1, 0, 0, 0, 0, time.UTC)
	err := &client.TransportError{Err: errors.New("partition")}
	for elapsed := time.Duration(0); elapsed <= time.Hour; elapsed += time.Minute {
		f.record(log, now.Add(elapsed), err, time.Minute, 0)
	}
	n := len(logs.find(slog.LevelWarn, "host heartbeat failed")) + len(logs.find(slog.LevelWarn, "host heartbeat still failing"))
	testassert.False(t, n > 7, "heartbeat warnings %d", n)
	f.record(log, now.Add(time.Hour), &api.Error{Code: api.CodeNotReady}, time.Minute, 0)
	f.record(log, now.Add(time.Hour), &api.Error{Code: api.CodeHostNameConflict}, time.Minute, 0)
	conflicts := logs.find(slog.LevelError, "host heartbeat failed")
	hint, ok := attr(conflicts[0], "hint")
	testassert.False(t, !ok || hint.String() != "set host.name in config.json", "host conflict lost its repair hint")

	f.record(log, now.Add(time.Hour), errors.New("local read"), time.Minute, 0)
	f.record(log, now.Add(time.Hour), nil, 0, 0)
	testassert.False(t, len(logs.find(slog.LevelWarn, "host heartbeat failed")) != 3 || len(logs.find(slog.LevelError, "host heartbeat failed")) != 1 || len(logs.find(slog.LevelInfo, "host heartbeat restored")) != 1, "heartbeat transitions missing")
}

// countRenewalsTransport counts actual outgoing requests independently of
// the worker's outage counters and still uses the real HTTP transport.
type countRenewalsTransport struct{ calls *atomic.Int64 }

func (c countRenewalsTransport) RoundTrip(r *http.Request) (*http.Response, error) {
	if _, ok := isRenewal(r); ok {
		c.calls.Add(1)
	}
	return http.DefaultTransport.RoundTrip(r)
}

func TestNewFailedCredentialDoesNotMoveExistingProbeTime(t *testing.T) {
	h := newHarness(t)
	_, c := h.claimed("probe-time")
	h.partition()
	h.advance(15 * time.Second)
	h.loop.renewRound(t.Context())
	h.advance(api.DefaultTTL)
	h.loop.renewRound(t.Context())
	s := h.loop.servers[c.ServerURL]
	next, step, attempts := s.nextAttempt, s.step, s.attempts
	fresh := c
	fresh.ExecutionID = "new-during-outage"
	testassert.NoErr(t, remote.WriteCredential(h.home, fresh))
	h.advance(time.Second)
	h.loop.renewRound(t.Context())
	s = h.loop.servers[c.ServerURL]
	testassert.False(t, s.attempts != attempts+1 || s.step != step || !s.nextAttempt.Equal(next), "new failed credential changed existing probe schedule")
	testassert.HasKey(t, h.loop.disconnected, keyOf(fresh), "new credential was gated before its first failure")
	assertLeasesKept(t, h)
}

// A fresh credential can establish recovery before the next scheduled probe.
// This is separate from recovery driven only by the original credentials.
func TestNewCredentialRenewsBeforePendingOutageProbe(t *testing.T) {
	h := newHarness(t)
	for i := range 3 {
		h.claimed(fmt.Sprintf("fresh-%d", i))
	}
	heal := h.partition()
	for range 3600 {
		h.advance(time.Second)
		h.loop.renewRound(t.Context())
	}
	for h.loop.servers[h.http.URL].nextAttempt.Sub(h.now()) <= 15*time.Second {
		h.advance(time.Second)
		h.loop.renewRound(t.Context())
	}
	next := h.loop.servers[h.http.URL].nextAttempt
	heal()
	_, fresh := h.claimed("recovered-new")
	h.advance(15 * time.Second)
	h.loop.renewRound(t.Context())
	testassert.True(t, h.now().Before(next), "fixture did not precede the probe")
	found := false
	for _, c := range mustCredentials(t, h.home) {
		if keyOf(c) == keyOf(fresh) {
			found = true
			testassert.False(t, !c.RenewedAt.Equal(h.now()) || c.Generation != fresh.Generation, "fresh credential did not renew at first due tick")
		}
	}
	testassert.False(t, !found || len(h.loop.servers) != 0, "fresh answer did not establish recovery")
	assertLeasesKept(t, h)
}

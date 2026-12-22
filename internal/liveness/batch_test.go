package liveness

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"log/slog"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"testing"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/server"
	"github.com/dualface/kander/v2/internal/testassert"
	"github.com/dualface/kander/v2/internal/testkit"
)

func batchInputs(count int) []TaskInput {
	inputs := make([]TaskInput, count)
	for i := range inputs {
		id := strconv.Itoa(i)
		inputs[i] = TaskInput{Entry: board.Entry{TaskID: id}, Text: "- SESSION: codex wanted\n- WINDOW: herdr:w1:t1:w1:p" + id + "\n- OWNER: codex\n- STARTED_AT: 2026-09-08 02:07\n"}
	}
	return inputs
}

func installBatchFake(t *testing.T, fast bool) string {
	t.Helper()
	installPOSIXFakes(t, true)
	dir := t.TempDir()
	t.Setenv("BATCH_EVENTS", filepath.Join(dir, "events"))
	t.Setenv("BATCH_PIDS", dir)
	script := `#!/bin/sh
printf 'start %s\n' "$3" >> "$BATCH_EVENTS"
echo $$ > "$BATCH_PIDS/$3"
`
	if fast {
		script += `if [ "$3" = w1:p0 ]; then
 /bin/sleep 0.05
 printf 'end %s\n' "$3" >> "$BATCH_EVENTS"
 echo '{"result":{"pane":{"pane_id":"w1:p0","agent":"codex","agent_status":"blocked","agent_session":{"value":"wanted"}}}}'
 exit 0
fi
`
	}
	script += "exec /bin/sleep 3\n"
	testassert.NoErr(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), "herdr"), []byte(script), 0o755))
	return dir
}

func batchProbeStarted(dir, pane string) error {
	path := filepath.Join(dir, pane)
	deadline := time.Now().Add(5 * time.Second)
	for {
		if data, err := os.ReadFile(path); err == nil && len(data) > 0 {
			return nil
		}
		if time.Now().After(deadline) {
			return errors.New("probe never started")
		}
		time.Sleep(time.Millisecond)
	}
}

func assertBatchPeakAndCleanup(t *testing.T, dir string, wantPeak, wantStarts int) {
	t.Helper()
	data := []byte(testkit.ReadFile(t, filepath.Join(dir, "events")))
	active, peak, starts := 0, 0, 0
	for _, line := range strings.Split(strings.TrimSpace(string(data)), "\n") {
		if strings.HasPrefix(line, "start ") {
			active++
			starts++
			peak = max(peak, active)
		} else {
			active--
		}
	}
	testassert.False(t, peak != wantPeak || starts != wantStarts, "peak=%d starts=%d; want %d/%d; events=%s", peak, starts, wantPeak, wantStarts, data)
	if runtime.GOOS != "linux" {
		t.Log("process disappearance assertion requires Linux /proc; command concurrency was checked")
		return
	}
	files, err := filepath.Glob(filepath.Join(dir, "w1:p*"))
	testassert.NoErr(t, err)
	for _, file := range files {
		pid, err := os.ReadFile(file)
		testassert.NoErr(t, err)
		value, err := strconv.Atoi(strings.TrimSpace(string(pid)))
		testassert.False(t, err != nil || value <= 0, "invalid probe PID record %q: %v", pid, err)
		testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Stat(filepath.Join("/proc", strings.TrimSpace(string(pid)))))), "owned probe process %s remains", pid)
	}
}

func TestBatchMixedCommandsShareTotalBudget(t *testing.T) {
	resetLang(t)
	dir := installBatchFake(t, true)
	inputs := batchInputs(12)
	started := time.Now()
	reports := ClassifyTasksContext(context.Background(), inputs, BatchOptions{Budget: 2 * time.Second, Concurrency: 2})
	elapsed := time.Since(started)
	testassert.False(t, elapsed < 2*time.Second || elapsed > 2750*time.Millisecond, "batch elapsed=%s; 12 tasks share 2s", elapsed)
	testassert.Eq(t, len(reports), len(inputs), "reports")
	for i, rep := range reports {
		testassert.False(t, rep.TaskID != inputs[i].Entry.TaskID || rep.Identity != identityFrom(inputs[i].Entry, inputs[i].Text), "input order/identity lost: %+v", rep)
		if i == 0 {
			testassert.False(t, rep.Status != Alive || rep.RuntimeState != "blocked" || !rep.ValidFor(inputs[i].Entry, inputs[i].Text) || rep.ObservedAt.Before(started) || rep.ObservedAt.After(time.Now()), "completed observation lost: %+v", rep)
		} else if rep.Status != Unknown || rep.ObservationValid || rep.NewWindow != "" || !strings.Contains(rep.Detail, "探测期限已耗尽") {
			t.Fatalf("expired observation=%+v", rep)
		}
		testassert.False(t, i >= 3 && !rep.ObservedAt.IsZero(), "unstarted task has observation time: %+v", rep)
	}
	assertBatchPeakAndCleanup(t, dir, 2, 3)
}

func TestBatchDefaultConcurrencyCancellationJoinsWorkers(t *testing.T) {
	resetLang(t)
	dir := installBatchFake(t, false)
	baseline := runtime.NumGoroutine()
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	done := make(chan []Report, 1)
	go func() { done <- ClassifyTasksContext(ctx, batchInputs(30), BatchOptions{}) }()
	ready := false
	for deadline := time.Now().Add(time.Second); time.Now().Before(deadline); {
		files, _ := filepath.Glob(filepath.Join(dir, "w1:p*"))
		if len(files) == DefaultBatchConcurrency {
			ready = true
			for _, file := range files {
				data, err := os.ReadFile(file)
				pid, parseErr := strconv.Atoi(strings.TrimSpace(string(data)))
				if err != nil || parseErr != nil || pid <= 0 {
					ready = false
					break
				}
			}
			if ready {
				break
			}
		}
		time.Sleep(time.Millisecond)
	}
	started := time.Now()
	cancel()
	reports := <-done
	testassert.False(t, !ready || time.Since(started) > 300*time.Millisecond, "ready=%v cancellation took %s", ready, time.Since(started))
	for _, rep := range reports {
		testassert.False(t, rep.Status != Unknown || rep.ObservationValid || !strings.Contains(rep.Detail, "探测已取消"), "report=%+v", rep)
	}
	assertBatchPeakAndCleanup(t, dir, DefaultBatchConcurrency, DefaultBatchConcurrency)
	for deadline := time.Now().Add(300 * time.Millisecond); runtime.NumGoroutine() > baseline && time.Now().Before(deadline); {
		time.Sleep(time.Millisecond)
	}
	n := runtime.NumGoroutine()
	testassert.False(t, n > baseline, "goroutines before=%d after=%d", baseline, n)
}

func TestBatchEarlierCallerDeadlineWins(t *testing.T) {
	resetLang(t)
	dir := installBatchFake(t, false)
	started := time.Now()
	ctx, cancel := context.WithTimeout(context.Background(), 200*time.Millisecond)
	defer cancel()
	reports := ClassifyTasksContext(ctx, batchInputs(8), BatchOptions{Budget: time.Second, Concurrency: 2})
	elapsed := time.Since(started)
	testassert.False(t, elapsed < 200*time.Millisecond || elapsed > 500*time.Millisecond, "caller deadline ignored: %s", elapsed)
	for _, rep := range reports {
		testassert.False(t, rep.Status != Unknown || rep.ObservationValid, "report=%+v", rep)
	}
	assertBatchPeakAndCleanup(t, dir, 2, 2)
}

func TestBatchUncollectedAndReadErrors(t *testing.T) {
	resetLang(t)
	reports := ClassifyTasksContext(context.Background(), nil, BatchOptions{})
	testassert.False(t, len(reports) != 0, reports)
	inputs := batchInputs(1)
	inputs[0].ReadError = errors.New("document unavailable")
	rep := ClassifyTasksContext(context.Background(), inputs, BatchOptions{Concurrency: 100})[0]
	testassert.False(t, rep.Status != Unknown || !rep.ObservedAt.IsZero() || rep.ValidFor(inputs[0].Entry, inputs[0].Text) || !strings.Contains(rep.Detail, "document unavailable"), "read failure=%+v", rep)
	inputs[0].ReadError = nil
	for lang, want := range map[string]string{"cn": "批量任务未采集", "en": "Batch task not observed", "ja": "バッチ内のタスクは未観測です"} {
		config.ApplyLanguageArgument([]string{"kander", "--lang", lang})
		ctx, cancel := context.WithCancel(context.Background())
		cancel()
		rep = ClassifyTasksContext(ctx, inputs, BatchOptions{})[0]
		testassert.False(t, rep.Status != Unknown || !rep.ObservedAt.IsZero() || !strings.Contains(rep.Detail, want), "lang=%s report=%+v", lang, rep)
		line := formatReport(rep)
		testassert.False(t, strings.Contains(line, "liveness.observation") || !strings.Contains(line, "false") || !strings.Contains(line, Unknown), "lang=%s line=%s", lang, line)
	}
}

func TestObservationRejectsNewIdentityAndKeepsRuntimeSeparate(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	input := batchInputs(1)[0]
	for _, state := range []string{"idle", "working", "blocked", "done"} {
		script := "#!/bin/sh\necho '{\"result\":{\"pane\":{\"pane_id\":\"w1:p0\",\"agent\":\"codex\",\"agent_status\":\"" + state + "\",\"agent_session\":{\"value\":\"wanted\"}}}}'\n"
		testassert.NoErr(t, os.WriteFile(filepath.Join(os.Getenv("PATH"), "herdr"), []byte(script), 0o755))
		rep := ClassifyTasksContext(context.Background(), []TaskInput{input}, BatchOptions{})[0]
		testassert.False(t, rep.Status != Alive || rep.RuntimeState != state || !rep.ValidFor(input.Entry, input.Text), "state conflated with liveness: %+v", rep)
		for _, replacement := range [][2]string{{"codex wanted", "codex replacement"}, {"codex wanted", "claude wanted"}, {"w1:p0", "w1:p9"}, {"OWNER: codex", "OWNER: claude"}, {"02:07", "02:08"}} {
			testassert.False(t, rep.ValidFor(input.Entry, strings.ReplaceAll(input.Text, replacement[0], replacement[1])), "old observation accepted for changed %q", replacement[0])
		}
		testassert.False(t, rep.ValidFor(board.Entry{TaskID: "other"}, input.Text), "old observation accepted for another task")
		data, err := json.Marshal(rep)
		testassert.False(t, err != nil || !strings.Contains(string(data), `"observed_at":`) || !strings.Contains(string(data), `"runtime_state":"`+state+`"`), "JSON=%s err=%v", data, err)
	}
}

func TestBatchPreservesDriftAndTmuxRuntimeUnknown(t *testing.T) {
	resetLang(t)
	installPOSIXFakes(t, true)
	t.Setenv("KANBAN_HERDR_STALE_PANE", "w1:p0")
	t.Setenv("KANBAN_HERDR_SESSION", "wanted")
	t.Setenv("KANBAN_HERDR_STATUS", "done")
	t.Setenv("KANBAN_TMUX_PANE_SESSION", "wanted")
	inputs := batchInputs(2)
	inputs[1].Text = "- SESSION: codex wanted\n- WINDOW: tmux:$1:@1:%1\n"
	reports := ClassifyTasksContext(context.Background(), inputs, BatchOptions{})
	rep := reports[0]
	testassert.False(t, rep.Status != Drifted || rep.NewWindow != "herdr:w1:t9:w1:p9" || rep.RuntimeState != "done" || !rep.ValidFor(inputs[0].Entry, inputs[0].Text), "drift observation=%+v", rep)
	if rep := reports[1]; rep.Status != Alive || rep.RuntimeState != Unknown || !rep.ObservationValid {
		t.Fatalf("tmux presence is not an agent runtime state: %+v", rep)
	}
}

func remoteSubscriptionService(t *testing.T) (*remote.Session, *client.Project) {
	t.Helper()
	return remoteSubscriptionServiceBehind(t, func(h http.Handler) http.Handler { return h })
}

func remoteSubscriptionServiceBehind(t *testing.T, wrap func(http.Handler) http.Handler) (*remote.Session, *client.Project) {
	t.Helper()
	return remoteSubscriptionServiceWithHooks(t, server.Hooks{}, wrap)
}

func remoteSubscriptionServiceWithHooks(t *testing.T, hooks server.Hooks, wrap func(http.Handler) http.Handler) (*remote.Session, *client.Project) {
	t.Helper()
	srv, err := server.Open(server.Options{Hooks: hooks, DataDir: filepath.Join(t.TempDir(), "service"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(wrap(srv.Handler()))
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	clients := make([]*client.Client, 2)
	var info api.Project
	for i, id := range []string{"observer-host", "executor-host"} {
		clients[i], err = client.New(httpServer.URL, id)
		testassert.NoErr(t, err)
		info, err = clients[i].Register(t.Context(), "subscription-project", "")
		testassert.NoErr(t, err)
	}
	service := &remote.Session{ServerURL: httpServer.URL, Client: clients[0], Project: clients[0].Project(info.ID), Info: info, Home: t.TempDir()}
	return service, clients[1].Project(info.ID)
}
func subscriptionRemoteCard(t *testing.T, p *client.Project, slug string) api.Task {
	t.Helper()
	task, err := p.NewTask(t.Context(), "", api.NewTask{Type: "chore", Slug: slug, Title: "Remote subscriber fixture", Language: "en"})
	testassert.NoErr(t, err)
	text := strings.ReplaceAll(task.Text, "<FILL_IN>", "filled")
	text = strings.Replace(text, "- SIZE: small\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: small\n- DIFFICULTY: standard\n- RISK: low\n- SCALE: S\n", 1)
	text = strings.Replace(text, "- SIZE: large\n- DIFFICULTY:\n- RISK:\n- SCALE:\n", "- SIZE: large\n- DIFFICULTY: hard\n- RISK: high\n- SCALE: M\n", 1)
	text = strings.Replace(text, "## DISCUSSION\n", "## DISCUSSION\n\nSELF_REVIEW: PASS\nCARD_REVIEW: PASS\n", 1)
	task, err = p.PutDocument(t.Context(), "", task.TaskID, api.Document{Path: "spec.md", Text: text, ExpectedRevision: task.Revision}, nil)
	testassert.NoErr(t, err)
	return task
}
func TestRemoteSubscriptionUsesGenerationBoundAgentObservation(t *testing.T) {
	service, executor := remoteSubscriptionService(t)

	task := subscriptionRemoteCard(t, executor, "remote-agent")
	testassert.NoErr(t, testassert.ErrOf(executor.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := executor.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "executor-host", ExecutionID: "remote-agent-execution", Owner: "codex", Start: &api.StartInput{Session: "codex remote-session", Window: "tmux:$999:@999:%999"}})
	testassert.NoErr(t, err)
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	testassert.NoErr(t, testassert.ErrOf(executor.ObserveAgent(t.Context(), "", task.TaskID, api.AgentObservation{Status: "alive", Reason: "confirmed by the owning worker"}, proof)))
	subscription, err := newSubscription(subscribeOptions{Watch: []string{task.TaskID}, Refresh: 0.01, Heartbeat: 0.1})
	testassert.NoErr(t, err)
	subscription.service = service
	facts, err := subscription.readRemote(t.Context())
	testassert.NoErr(t, err)
	report := remoteObservation(task.TaskID, facts)
	testassert.False(t, report.Status != Alive || !report.ObservationValid || report.Channel != "server", "remote pane was probed locally or observation lost: %+v", report)

	facts.observedAt = facts.observedAt.Add(24 * time.Hour)
	report = remoteObservation(task.TaskID, facts)
	testassert.False(t, report.Status != Alive || facts.observedAt.Sub(report.ObservedAt) > time.Minute || report.ObservedAt.After(facts.observedAt), "client wall-clock offset invalidated service facts: %+v", report)
}

func TestRemoteCheckReadsServiceEvidenceWithoutLocalKanban(t *testing.T) {
	service, executor := remoteSubscriptionService(t)
	root := t.TempDir()
	t.Chdir(root)
	forbidden := filepath.Join(root, "forbidden-board")
	t.Setenv(board.EnvBoardDir, forbidden)
	t.Setenv(remote.EnvClientHome, service.Home)
	t.Setenv(config.EnvConfig, filepath.Join(root, "scope-config.json"))
	cfg := config.DefaultConfig()
	cfg.WelcomeComplete = true
	cfg.Server.URL = service.ServerURL
	cfg.Project.Name = service.Info.Name
	testassert.NoErr(t, testassert.ErrOf(config.Save(cfg)))
	task := subscriptionRemoteCard(t, executor, "check-remote")
	code, out, stderr := capture(t, func() int { return RunCheckRemote([]string{task.TaskID}, false) })
	testassert.Eq(t, code, 0, "remote check: %d %s %s", code, out, stderr)
	testassert.True(t, os.IsNotExist(testassert.ErrOf(os.Lstat(forbidden))), "check used local board")
}

func runSingleRemote(t *testing.T, service *remote.Session, opts subscribeOptions, act func()) ([]subscriptionEvent, error) {
	t.Helper()
	return runSingleRemoteObserved(t, service, opts, act, nil)
}

func runSingleRemoteObserved(t *testing.T, service *remote.Session, opts subscribeOptions, act func(), observe func(subscriptionEvent)) ([]subscriptionEvent, error) {
	t.Helper()
	opts.Follow = false
	ctx, cancel := context.WithTimeout(t.Context(), 15*time.Second)
	defer cancel()
	seen := make(chan struct{})
	writer := &clockEvents{onEvent: func(event subscriptionEvent) error {
		if observe != nil {
			observe(event)
		}
		if event.Event == "snapshot" {
			closeOnce(seen)
		}
		return nil
	}}
	done := make(chan error, 1)
	go func() { done <- subscribeContext(ctx, service.Location(""), opts, writer, service) }()
	select {
	case <-seen:
	case err := <-done:
		t.Fatalf("subscription ended before its snapshot: %v", err)
	case <-time.After(10 * time.Second):
		t.Fatal("no snapshot event")
	}
	act()
	select {
	case err := <-done:
		return writer.events, err
	case <-time.After(12 * time.Second):
		cancel()
		<-done
		t.Fatalf("single-event subscription did not end; events=%v", eventNames(writer.events))
	}
	return nil, nil
}

func TestSingleEventExitsAfterClaimChange(t *testing.T) {
	service, executor := remoteSubscriptionService(t)

	task := subscriptionRemoteCard(t, executor, "single-claim")
	testassert.NoErr(t, testassert.ErrOf(executor.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	grant, err := executor.Claim(t.Context(), "", task.TaskID, api.ClaimRequest{BranchMode: "main-develop", ClientID: "executor-host", ExecutionID: "single-claim-run", Owner: "codex", Start: &api.StartInput{Session: "codex single-session", Window: "tmux:$999:@999:%999"}})
	testassert.NoErr(t, err)
	proof := client.Claim{Token: grant.Token, Generation: grant.Claim.Generation}
	events, err := runSingleRemote(t, service, subscribeOptions{Watch: []string{task.TaskID}, Refresh: 0.01, Heartbeat: 3600}, func() {
		testassert.CheckNoErr(t, testassert.ErrOf(executor.ObserveAgent(t.Context(), "", task.TaskID, api.AgentObservation{Status: "alive", Reason: "confirmed by the owning worker"}, proof)))
	})
	requireEventNames(t, events, err, "snapshot", "claim-change")
	got := events[1].Updated
	testassert.False(t, len(got) != 1 || got[0] != task.TaskID, "claim-change names %v, want %s", got, task.TaskID)
}

func TestSingleEventExitsAfterSnapshotReset(t *testing.T) {
	var polls atomic.Int32

	service, executor := remoteSubscriptionServiceBehind(t, func(next http.Handler) http.Handler {
		return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
			if strings.HasSuffix(r.URL.Path, "/events") && r.URL.Query().Get("cursor") != "" && polls.Add(1) == 1 {
				query := r.URL.Query()
				query.Set("cursor", "unknown-epoch:1")
				r.URL.RawQuery = query.Encode()
			}
			next.ServeHTTP(w, r)
		})
	})

	task := subscriptionRemoteCard(t, executor, "single-reset")
	events, err := runSingleRemote(t, service, subscribeOptions{Watch: []string{task.TaskID}, Refresh: 0.01, Heartbeat: 3600}, func() {})
	requireEventNames(t, events, err, "snapshot", "snapshot-reset")
	testassert.True(t, events[1].ReconciliationRequired, "snapshot-reset does not require reconciliation: %+v", events[1])
}

func TestSingleEventExitsAfterStartOrderChange(t *testing.T) {
	srv, err := server.Open(server.Options{DataDir: filepath.Join(t.TempDir(), "service"), Logger: slog.New(slog.NewTextHandler(io.Discard, nil))})
	testassert.NoErr(t, err)
	httpServer := httptest.NewServer(srv.Handler())
	t.Cleanup(func() { httpServer.Close(); _ = srv.Close() })
	observer, err := client.New(httpServer.URL, "c-00000000000a-hosta")
	testassert.NoErr(t, err)
	info, err := observer.Register(t.Context(), "orders", "https://example.invalid/orders.git")
	testassert.NoErr(t, err)
	host, _ := client.New(httpServer.URL, "c-00000000000b-hostb")
	testassert.NoErr(t, testassert.ErrOf(host.Heartbeat(t.Context(), api.HostHeartbeat{ClientID: "c-00000000000b-hostb", Name: "hostb", WorkerID: "w-1", Version: "test", Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: []api.HostProject{{Project: "orders", ProjectID: api.ProjectID("orders"), Agents: []string{"claude"}, Launchers: []string{"tmux-session"}}}}, 0)))
	project := observer.Project(info.ID)
	task := subscriptionRemoteCard(t, project, "ordered")
	testassert.NoErr(t, testassert.ErrOf(project.Move(t.Context(), "", task.TaskID, api.Move{State: "todo"}, nil)))
	service := &remote.Session{ServerURL: httpServer.URL, Client: observer, Project: project, Info: info, Home: t.TempDir()}
	var order api.StartOrder
	events, err := runSingleRemote(t, service, subscribeOptions{Watch: []string{task.TaskID}, Refresh: 0.01, Heartbeat: 3600}, func() {
		var createErr error
		order, createErr = project.CreateStartOrder(t.Context(), "", api.NewStartOrder{TaskID: task.TaskID, Host: "hostb"})
		testassert.CheckNoErr(t, createErr)
	})
	requireEventNames(t, events, err, "snapshot", "start-order-change")
	got := events[1].StartOrders
	testassert.False(t, len(got) != 1 || got[0].OrderID != order.ID || got[0].State != api.StartOrderPending || got[0].TaskID != task.TaskID, "start-order-change = %+v, want order %s", got, order.ID)
}

type pendingSnapshotRefusals struct {
	mu      sync.Mutex
	enabled bool
	limit   int
	refused int
}

func (p *pendingSnapshotRefusals) on() {
	p.mu.Lock()
	defer p.mu.Unlock()
	p.enabled = true
}

func (p *pendingSnapshotRefusals) count() int {
	p.mu.Lock()
	defer p.mu.Unlock()
	return p.refused
}

func (p *pendingSnapshotRefusals) wrap(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodPost && strings.HasSuffix(r.URL.Path, "/snapshot") {
			p.mu.Lock()
			refuse := p.enabled && p.refused < p.limit
			if refuse {
				p.refused++
			}
			p.mu.Unlock()
			if refuse {
				w.Header().Set("Content-Type", "application/json")
				w.WriteHeader(http.StatusServiceUnavailable)
				_, _ = w.Write([]byte(`{"code":"not_ready","message":"Board transaction op-test is unfinished","board_code":"board.transaction_pending"}`))
				return
			}
		}
		next.ServeHTTP(w, r)
	})
}

func nextRuntimeEventWithin(t *testing.T, events runtimeEvents, limit time.Duration) subscriptionEvent {
	t.Helper()
	select {
	case event := <-events:
		return event
	case <-time.After(limit):
		t.Fatal("subscription event deadline")
		return subscriptionEvent{}
	}
}

func TestRemoteSubscriptionRetriesTransactionPendingRefusal(t *testing.T) {
	t.Run("explicit-task", func(t *testing.T) {

		refusals := &pendingSnapshotRefusals{limit: 6}
		service, executor := remoteSubscriptionServiceBehind(t, refusals.wrap)

		member := subscriptionRemoteCard(t, executor, "pending-member")
		events, done := runRemotePendingSubscription(t, service, subscribeOptions{Watch: []string{member.TaskID}, Refresh: 0.1, Heartbeat: 900, Follow: true})
		initial := nextRuntimeEvent(t, events, func(event subscriptionEvent) bool { return event.Event == "snapshot" })
		testassert.Eq(t, initial.Tasks[member.TaskID], "backlog", "service snapshot")
		refusals.on()
		testassert.NoErr(t, testassert.ErrOf(executor.Move(t.Context(), "", member.TaskID, api.Move{State: "todo"}, nil)))
		changed := nextRuntimeEventWithin(t, events, 15*time.Second)
		testassert.False(t, changed.Event != "state-change" || changed.ReadStatus != "committed" || !slices.ContainsFunc(changed.Changed, func(c changeEvent) bool { return c.TaskID == member.TaskID && c.From == "backlog" && c.To == "todo" }), "first event after the refusals: %+v", changed)
		testassert.Eq(t, refusals.count(), 6, "refused")
		assertRunning(t, done)
	})
}

func runRemotePendingSubscription(t *testing.T, service *remote.Session, opts subscribeOptions) (runtimeEvents, <-chan error) {
	t.Helper()
	events := make(runtimeEvents, 64)
	ctx, cancel := context.WithCancel(t.Context())
	done := make(chan error, 1)
	go func() { done <- subscribeContext(ctx, service.Location(""), opts, events, service) }()
	t.Cleanup(func() {
		cancel()
		select {
		case err := <-done:
			testassert.CheckFalse(t, err != nil && !errors.Is(err, context.Canceled), err)
		case <-time.After(3 * time.Second):
			t.Error("remote subscription did not join")
		}
	})
	return events, done
}

func assertRunning(t *testing.T, done <-chan error) {
	t.Helper()
	select {
	case err := <-done:
		t.Fatalf("subscription ended: %v", err)
	default:
	}
}

package worker

import (
	"bufio"
	"bytes"
	"cmp"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"log/slog"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/statemachine/workerguards"
	"github.com/dualface/kander/v2/internal/terminal"
	_ "github.com/dualface/kander/v2/internal/terminal/builtin"
)

const (
	defaultHostRescan     = 5 * time.Second
	defaultHeartbeatWait  = api.HostHeartbeatMaxWait
	maxHeartbeatBackoff   = 60 * time.Second
	minReportBackoff      = 2 * time.Second
	maxReportBackoff      = 60 * time.Second
	startChildTimeout     = 15 * time.Minute
	startChildOutputLimit = 1 << 20
)

type hostAgent struct {
	handoffs      map[handoffJob]bool
	handoffOffset int
	o             Options
	env           *environment
	workerID      string
	log           *slog.Logger
	rules         *rulesUpdater
	queue         chan queuedOrder
	mu            sync.Mutex
	paused        chan struct{}
	running       bool
	activeOrders  int
	checking      map[hostCheck]bool
	known         map[string]string
	reconcile     map[string]orderReconciliation
	outcomes      map[string]*orderOutcome
	loops         map[string]context.CancelFunc
	wg            sync.WaitGroup
}

type orderReconciliation struct {
	due        time.Time
	delay      time.Duration
	generation uint64
}

type orderOutcome struct {
	failure api.StartOrderFailure
	key     string
	due     time.Time
	backoff time.Duration
	queued  bool
}

func newWorkerID() string {
	b := make([]byte, 8)
	if _, err := rand.Read(b); err != nil {
		panic(err)
	}
	return "w-" + hex.EncodeToString(b)
}

func (w *loop) startHost(ctx context.Context) {
	if w.hostStop == nil {
		w.hostStop = w.startHostAgent(ctx)
	}
}

func (w *loop) stopHost() {
	if w.hostStop != nil {
		w.hostStop()
		w.hostStop = nil
	}
}

func (w *loop) startHostAgent(ctx context.Context) func() {
	if !w.o.AcceptOrders {
		return func() {}
	}
	h := &hostAgent{o: w.o, env: w.env, workerID: w.instance, log: w.o.Logger.With("component", "host"), queue: make(chan queuedOrder, 64), known: map[string]string{}, outcomes: map[string]*orderOutcome{}, loops: map[string]context.CancelFunc{}}
	if previous := w.host; previous != nil {
		for id, outcome := range previous.outcomes {
			outcome.queued = false
			h.outcomes[id] = outcome
			h.known[id] = previous.known[id]
		}
		h.rules = previous.rules
	}
	if h.rules == nil {
		h.rules = newRulesUpdater(w.o, w.instance, h.log)
	}
	w.host = h
	ctx, cancel := context.WithCancel(ctx)
	h.wg.Add(5)
	go h.supervise(ctx)
	for range 4 {
		go h.execute(ctx)
	}
	h.wg.Go(func() { h.rules.runNotifications(ctx) })
	h.log.Info("host agent started", "worker_id", h.workerID)
	return func() {
		cancel()
		h.wg.Wait()
	}
}

func (h *hostAgent) supervise(ctx context.Context) {
	defer h.wg.Done()
	ticker := time.NewTicker(h.o.HostRescan)
	defer ticker.Stop()
	for {
		record, err := remote.ReadHostRecord(h.o.Home)
		if err != nil {
			h.log.Warn("host.json could not be read", "error", err)
		} else {
			h.reconcileLoops(ctx, record.ServerURLs())
			h.recoverHandoffs(ctx, record)
		}
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		}
	}
}

func (h *hostAgent) reconcileLoops(ctx context.Context, urls []string) {
	h.mu.Lock()
	defer h.mu.Unlock()
	for url, stop := range h.loops {
		if !slices.Contains(urls, url) {
			stop()
			delete(h.loops, url)
		}
	}
	for _, url := range urls {
		if _, running := h.loops[url]; running {
			continue
		}
		loopCtx, stop := context.WithCancel(ctx)
		h.loops[url] = stop
		h.wg.Add(1)
		go h.heartbeats(loopCtx, url)
	}
}

func (h *hostAgent) heartbeats(ctx context.Context, url string) {
	defer h.wg.Done()
	log := h.log.With("server", url)
	backoff := time.Duration(0)
	var failures heartbeatFailures
	rulesUnsupported := false
	after := h.o.After
	if after == nil {
		after = time.After
	}
	for ctx.Err() == nil {
		if backoff > 0 {
			select {
			case <-ctx.Done():
				return
			case <-after(backoff):
			}
		}
		result, c, err := h.beatWithRules(ctx, url, &rulesUnsupported)
		if err != nil {
			if ctx.Err() != nil {
				return
			}
			rulesUnsupported = false
			backoff = min(max(2*backoff, 5*time.Second), maxHeartbeatBackoff)
			failures.record(log, h.now(), err, backoff, h.o.OutageSummary, c != nil)
			continue
		}
		failures.record(log, h.now(), nil, 0, h.o.OutageSummary)
		backoff = 0
		if result.Host.Conflict != "" {
			log.Error("the server saw two workers of this client ID", "conflict", result.Host.Conflict)
		}
		if len(result.Checks) > 0 && c.Protocol() >= api.ScheduleProtocolVersion && result.Host.Conflict == "" {
			h.takeChecks(ctx, c, result.Checks)
			backoff = time.Second
		}
		if h.takeOrders(ctx, log, c, result.Orders) {
			backoff = time.Second
		}
	}
}

func (h *hostAgent) beat(ctx context.Context, url string) (api.HostHeartbeatResult, *client.Client, error) {
	return h.beatWithRules(ctx, url, nil)
}

func (h *hostAgent) beatWithRules(ctx context.Context, url string, rulesUnsupported *bool) (api.HostHeartbeatResult, *client.Client, error) {
	id, err := remote.ClientID(h.o.Home)
	if err != nil {
		return api.HostHeartbeatResult{}, nil, err
	}
	name, err := remote.HostName(h.o.Home)
	if err != nil {
		return api.HostHeartbeatResult{}, nil, err
	}
	c, err := client.New(url, id)
	if err != nil {
		return api.HostHeartbeatResult{}, nil, err
	}
	c.Retries = 0
	verCtx, verCancel := context.WithTimeout(ctx, 10*time.Second)
	_, verErr := c.CheckCompatible(verCtx)
	verCancel()
	if verErr != nil {
		return api.HostHeartbeatResult{}, c, verErr
	}
	if h.rules != nil && (rulesUnsupported == nil || !*rulesUnsupported) {
		if h.rules.syncBeforeHeartbeat(ctx, h.log.With("server", url), c, id, name, h.workerID) && rulesUnsupported != nil {
			*rulesUnsupported = true
		}
	}
	record, err := remote.ReadHostRecord(h.o.Home)
	if err != nil {
		return api.HostHeartbeatResult{}, nil, err
	}
	hb := api.HostHeartbeat{ClientID: id, Name: name, WorkerID: h.workerID, Version: h.o.Version(), Accepting: true, OrderProtocol: api.StartOrderProtocol, Projects: []api.HostProject{}}
	selected := heartbeatRegistrations(record.Projects, url)
	var liveLaunchers []string
	if len(selected) > 0 {
		liveLaunchers = h.liveBackgroundLaunchers(record)
	}
	for _, reg := range selected {
		projectID := reg.EffectiveProjectID()
		project := api.HostProject{Project: reg.Project, ProjectID: projectID, Agents: []string{}, Launchers: slices.Clone(liveLaunchers)}
		if scan, ok := record.ScanOf(url, projectID); ok {
			for _, agent := range scan.Agents {
				if api.ValidIdentity(agent.Name) {
					project.Agents = append(project.Agents, agent.Name)
				}
			}
		}
		hb.Projects = append(hb.Projects, project)
	}
	callCtx, cancel := context.WithTimeout(ctx, h.o.HeartbeatWait+30*time.Second)
	defer cancel()
	result, err := c.Heartbeat(callCtx, hb, h.o.HeartbeatWait)
	return result, c, err
}

func heartbeatRegistrations(projects []remote.ProjectRegistration, url string) []remote.ProjectRegistration {
	var candidates []remote.ProjectRegistration
	for _, reg := range projects {
		if reg.ServerURL != url {
			continue
		}
		if !api.ValidProjectName(reg.Project) || !api.ValidProjectID(reg.EffectiveProjectID()) {
			continue
		}
		candidates = append(candidates, reg)
	}
	slices.SortFunc(candidates, compareRegistrationPriority)
	seenNames := make(map[string]bool, len(candidates))
	seenIDs := make(map[string]bool, len(candidates))
	selected := make([]remote.ProjectRegistration, 0, len(candidates))
	for _, reg := range candidates {
		id := reg.EffectiveProjectID()
		if seenNames[reg.Project] || seenIDs[id] {
			continue
		}
		seenNames[reg.Project] = true
		seenIDs[id] = true
		selected = append(selected, reg)
	}
	slices.SortFunc(selected, func(a, b remote.ProjectRegistration) int {
		return cmp.Or(strings.Compare(a.Project, b.Project), strings.Compare(a.EffectiveProjectID(), b.EffectiveProjectID()))
	})
	return selected
}

func compareRegistrationPriority(a, b remote.ProjectRegistration) int {
	return cmp.Or(
		b.RegisteredAt.Compare(a.RegisteredAt),
		strings.Compare(a.Project, b.Project),
		strings.Compare(a.EffectiveProjectID(), b.EffectiveProjectID()),
		strings.Compare(a.Root, b.Root),
	)
}

func (h *hostAgent) liveBackgroundLaunchers(record remote.HostRecord) []string {
	path := process.Getenv("PATH")
	if (!ownsPath(h.env.source()) || path == "") && record.Scan != nil && record.Scan.Path != "" {
		path = record.Scan.Path
	}
	lookPath := func(name string) (string, error) {
		return process.LookPathIn(path, name)
	}
	getenv := func(name string) string {
		if name == "PATH" || (runtime.GOOS == "windows" && strings.EqualFold(name, "PATH")) {
			return path
		}
		return process.Getenv(name)
	}
	launchers := terminal.LiveBackgroundLaunchers(runtime.GOOS == "windows", getenv, lookPath)
	if launchers == nil {
		return []string{}
	}
	return launchers
}

func (h *hostAgent) takeOrders(ctx context.Context, log *slog.Logger, c *client.Client, orders []api.StartOrder) bool {
	h.forgetFinished(c.ServerURL(), orders)
	failed := false
	for _, order := range orders {
		switch evalHostTakeOrder(order, c.ClientID()) {
		case workerguards.HostTakeActionSkip:
			continue
		case workerguards.HostTakeActionAcceptThenQueue:
			callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
			accepted, err := c.Project(order.ProjectID).AcceptStartOrder(callCtx, client.NewKey(), order.ID)
			cancel()
			if err != nil {
				failed = true
				log.Warn("start order could not be accepted", "order", order.ID, "task", order.TaskID, "error", err)
				continue
			}
			log.Info("start order accepted", "order", order.ID, "task", order.TaskID)
			order = accepted
		}
		accepted := order.State == api.StartOrderAccepted
		h.mu.Lock()
		_, known := h.known[order.ID]
		if retry := h.reconcile[order.ID]; accepted && order.Generation != 0 && retry.generation == order.Generation && !retry.due.IsZero() && !h.now().Before(retry.due) {
			known = false
			retry.due = time.Time{}
			h.reconcile[order.ID] = retry
		}
		out := h.outcomes[order.ID]
		queueAction := evalHostQueueOrder(accepted, known, out != nil, out != nil && out.queued, out != nil && !h.now().Before(out.due))
		if accepted {
			h.known[order.ID] = c.ServerURL()
		}
		if queueAction == workerguards.HostQueueActionQueueReport {
			out.queued = true
		}
		h.mu.Unlock()
		if queueAction == workerguards.HostQueueActionSkip {
			continue
		}
		report := queueAction == workerguards.HostQueueActionQueueReport
		select {
		case h.queue <- queuedOrder{order: order, client: c, report: report}:
		case <-ctx.Done():
			return failed
		}
	}
	return failed
}

func (h *hostAgent) forgetFinished(url string, orders []api.StartOrder) {
	listed := map[string]bool{}
	for _, order := range orders {
		listed[order.ID] = true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	for id, server := range h.known {
		if server == url && !listed[id] {
			delete(h.known, id)
			delete(h.outcomes, id)
			delete(h.reconcile, id)
		}
	}
}

type queuedOrder struct {
	order  api.StartOrder
	client *client.Client
	report bool
}

func (h *hostAgent) pauseOrders() bool {
	if h == nil {
		return true
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.paused == nil {
		h.paused = make(chan struct{})
	}
	return !h.running
}

func (h *hostAgent) resumeOrders() {
	if h == nil {
		return
	}
	h.mu.Lock()
	defer h.mu.Unlock()
	if h.paused != nil {
		close(h.paused)
		h.paused = nil
	}
}

func (h *hostAgent) beginOrder(ctx context.Context) bool {
	for ctx.Err() == nil {
		h.mu.Lock()
		paused := h.paused
		if paused == nil {
			h.activeOrders++
			h.running = true
			h.mu.Unlock()
			return true
		}
		h.mu.Unlock()
		select {
		case <-ctx.Done():
			return false
		case <-paused:
		}
	}
	return false
}

func (h *hostAgent) execute(ctx context.Context) {
	defer h.wg.Done()
	for {
		select {
		case <-ctx.Done():
			return
		case queued := <-h.queue:
			if queued.report {
				h.settle(ctx, h.log.With("order", queued.order.ID, "task", queued.order.TaskID), queued.client.Project(queued.order.ProjectID), queued.order.ID)
				continue
			}
			if !h.beginOrder(ctx) {
				return
			}
			h.run(ctx, queued.client, queued.order)
			h.mu.Lock()
			h.activeOrders--
			h.running = h.activeOrders != 0
			h.mu.Unlock()
		}
	}
}

func (h *hostAgent) run(ctx context.Context, c *client.Client, order api.StartOrder) {
	log := h.log.With("order", order.ID, "task", order.TaskID)
	project := c.Project(order.ProjectID)
	readCtx, cancelRead := context.WithTimeout(ctx, 30*time.Second)
	current, err := project.StartOrder(readCtx, order.ID)
	cancelRead()
	if err != nil && order.ScheduleAttempt != 0 || evalHostRunPrecheck(err == nil, err == nil && current.State == api.StartOrderAccepted) == workerguards.HostRunActionAbort {
		if err != nil && order.ScheduleAttempt != 0 {
			h.mu.Lock()
			if order.Generation > 0 && !order.Shared {
				h.deferReconciliation(order)
			} else {
				delete(h.known, order.ID)
			}
			h.mu.Unlock()
		}
		log.Info("start order ended before its start ran", "state", current.State)
		return
	}
	if current.ScheduleAttempt != 0 {
		if c.Protocol() < api.ScheduleProtocolVersion || current.TargetClientID != c.ClientID() || current.ID != order.ID || current.TaskID != order.TaskID || current.ProjectID != order.ProjectID {
			return
		}
		order = current
		h.mu.Lock()
		retry := h.reconcile[order.ID]
		h.mu.Unlock()
		if retry.delay > 0 {
			check, stop := context.WithTimeout(ctx, 30*time.Second)
			task, err := project.Show(check, order.TaskID)
			var pending bool
			if err == nil {
				pending, err = remote.PendingOrderReceipt(check, h.o.Home, c.ServerURL(), order, task.Claim)
			}
			stop()
			if err != nil {
				h.mu.Lock()
				h.deferReconciliation(order)
				h.mu.Unlock()
				log.Warn("scheduled order reconciliation deferred", "error", err)
				return
			}
			if !pending {
				log.Info("scheduled order retained without proof of an unlaunched execution")
				return
			}
		}
	}
	record, err := remote.ReadHostRecord(h.o.Home)
	if err != nil {
		h.fail(ctx, log, project, order, "host_record_unreadable", err.Error())
		return
	}
	reg, found := registrationFor(record, c, order.ProjectID)
	if !found {
		h.fail(ctx, log, project, order, "registration_missing", config.Text("host.check_unregistered", order.ProjectID))
		return
	}
	checkCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	err = remote.CheckRegistration(checkCtx, c, reg, h.o.Home)
	cancel()
	if err != nil {
		h.fail(ctx, log, project, order, "registration_invalid", err.Error())
		return
	}
	exe, err := h.o.StartExecutable()
	if err != nil {
		h.fail(ctx, log, project, order, "executable_unknown", err.Error())
		return
	}
	scan, _ := record.ScanOf(reg.ServerURL, reg.EffectiveProjectID())
	cmd := process.Command(exe, startArguments(order)...)
	cmd.Dir = reg.Root
	cmd.Env = startEnvironmentWithAuth(h.o.Home, order.ID, startOrderAuth(order), record, scan, process.Environ(), h.env.source())
	var stdout, stderr bytes.Buffer
	cmd.Stdout, cmd.Stderr = &limited{w: &stdout, n: startChildOutputLimit}, &limited{w: &stderr, n: startChildOutputLimit}
	if order.Shared {
		cmd.Stdout, cmd.Stderr = nil, nil
	}
	process.Detach(cmd)
	log.Info("running kander start for the start order", "dir", reg.Root, "agent", order.Agent, "launcher", order.Launcher)
	if err := cmd.Start(); err != nil {
		h.fail(ctx, log, project, order, "start_not_run", err.Error())
		return
	}
	done := make(chan error, 1)
	go func() { done <- cmd.Wait() }()
	var runErr error
	var poll <-chan time.Time
	if order.Shared {
		ticker := time.NewTicker(time.Second)
		defer ticker.Stop()
		poll = ticker.C
	}
	timeout := time.NewTimer(startChildTimeout)
	defer timeout.Stop()
wait:
	for {
		select {
		case runErr = <-done:
			break wait
		case <-ctx.Done():
			log.Info("worker stops while kander start runs; the start continues")
			return
		case <-poll:
			readCtx, cancel := context.WithTimeout(ctx, 10*time.Second)
			now, err := project.StartOrder(readCtx, order.ID)
			cancel()
			if err == nil && api.StartOrderFinal(now.State) {
				return
			}
		case <-timeout.C:
			if order.Shared {
				return
			}
			_ = cmd.Process.Kill()
			runErr = <-done
			break wait
		}
	}
	code, message := childFailure(stderr.Bytes(), runErr)
	log.Info("kander start finished", "error", runErr, "code", code)
	h.noteStartFailure(order, code)
	if code == "" {
		code, message = "start_without_claim", config.Text("host.start_without_claim")
	}
	h.fail(ctx, log, project, order, code, message)
}

func (h *hostAgent) noteStartFailure(order api.StartOrder, code string) {
	if code == startCodeExecutableNotFound && h.env != nil {
		h.env.missed("kander start: " + order.Agent + " " + order.Launcher)
	}
}

func (h *hostAgent) fail(ctx context.Context, log *slog.Logger, project *client.Project, order api.StartOrder, code, message string) {
	if len(message) > 2000 {
		message = message[:2000]
	}
	h.mu.Lock()
	h.outcomes[order.ID] = &orderOutcome{failure: api.StartOrderFailure{Code: code, Message: message}, key: client.NewKey()}
	h.mu.Unlock()
	h.settle(ctx, log, project, order.ID)
}

func (h *hostAgent) deferReconciliation(order api.StartOrder) {
	if h.known[order.ID] == "" {
		return
	}
	if h.reconcile == nil {
		h.reconcile = make(map[string]orderReconciliation)
	}
	retry := h.reconcile[order.ID]
	if !retry.due.IsZero() || retry.generation != 0 && retry.generation != order.Generation {
		return
	}
	retry.generation = order.Generation
	retry.delay = min(max(5*time.Second, 2*retry.delay), time.Minute)
	retry.due = h.now().Add(retry.delay)
	h.reconcile[order.ID] = retry
}

func (h *hostAgent) settle(ctx context.Context, log *slog.Logger, project *client.Project, id string) {
	h.mu.Lock()
	out := h.outcomes[id]
	if out == nil {
		h.mu.Unlock()
		return
	}
	out.queued = false
	failure, key := out.failure, out.key
	h.mu.Unlock()
	readCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
	current, err := project.StartOrder(readCtx, id)
	cancel()
	switch evalHostSettleInspect(err, current) {
	case workerguards.HostSettleReadDrop:
		h.mu.Lock()
		delete(h.outcomes, id)
		if err == nil && current.State == api.StartOrderAccepted && current.ID == id && current.ScheduleAttempt > 0 && current.Generation != 0 && !current.Shared && failure.Code != "launch_unresolved" && failure.Code != api.CodeEvidenceIncomplete {
			h.deferReconciliation(current)
		}
		h.mu.Unlock()
		return
	case workerguards.HostSettleReadReportFail:
		callCtx, cancel := context.WithTimeout(ctx, 30*time.Second)
		_, err = project.FailStartOrder(callCtx, key, id, failure)
		cancel()
		switch evalHostSettleFailResult(err) {
		case workerguards.HostSettlePostDropLogged:
			h.dropOutcome(id)
			log.Info("start order failed", "code", failure.Code, "message", failure.Message)
			return
		case workerguards.HostSettlePostDropSilent:
			h.dropOutcome(id)
			return
		}
	}
	h.mu.Lock()
	if out := h.outcomes[id]; out != nil {
		out.backoff = min(max(2*out.backoff, minReportBackoff), maxReportBackoff)
		out.due = h.now().Add(out.backoff)
		log.Warn("start order failure could not be reported; a later heartbeat retries it", "code", failure.Code, "error", err, "retry_in", out.backoff)
	}
	h.mu.Unlock()
}

func (h *hostAgent) dropOutcome(id string) {
	h.mu.Lock()
	delete(h.outcomes, id)
	h.mu.Unlock()
}

func registrationFor(record remote.HostRecord, c *client.Client, projectID string) (remote.ProjectRegistration, bool) {
	var best remote.ProjectRegistration
	found := false
	for _, reg := range record.Projects {
		if reg.EffectiveProjectID() == projectID && c.ServerURL() == reg.ServerURL {
			if !found || compareRegistrationPriority(reg, best) < 0 {
				best, found = reg, true
			}
		}
	}
	return best, found
}

func startArguments(order api.StartOrder) []string {
	args := []string{"start", "--json"}
	if order.ScheduleAttempt > 0 && order.Shared {
		args = []string{"start"}
		order.Launcher = "foreground"
	}
	if order.Agent != "" {
		args = append(args, "--agent", order.Agent)
	}
	if order.Launcher != "" {
		args = append(args, "--launcher", order.Launcher)
	}
	return append(args, order.TaskID)
}

func startOrderAuth(order api.StartOrder) string {
	if order.Shared || order.AuthorizationID == "" || order.Launcher != "" {
		return ""
	}
	return order.AuthorizationID
}

func startEnvironment(home, order string, record remote.HostRecord, scan remote.ProjectScan, base []string, envSource string) []string {
	return startEnvironmentWithAuth(home, order, "", record, scan, base, envSource)
}

func startEnvironmentWithAuth(home, order, auth string, record remote.HostRecord, scan remote.ProjectScan, base []string, envSource string) []string {
	extra := map[string]string{remote.EnvClientHome: home, process.EnvStartOrder: order}
	if auth != "" {
		extra[process.EnvStartAuth] = auth
	}
	if !ownsPath(envSource) && record.Scan != nil && record.Scan.Path != "" {
		extra["PATH"] = record.Scan.Path
	}
	for _, agent := range scan.Agents {
		maps.Copy(extra, agent.Env)
	}
	var entries []string
	for _, name := range slices.Sorted(maps.Keys(extra)) {
		entries = append(entries, name+"="+extra[name])
	}
	env := process.DaemonEnvironmentOf(base)
	kept := env[:0]
	for _, entry := range env {
		name, _, _ := strings.Cut(entry, "=")
		if _, replaced := extra[name]; !replaced {
			kept = append(kept, entry)
		}
	}
	return append(kept, entries...)
}

const startCodeExecutableNotFound = "executable_not_found"

func childFailure(stderr []byte, runErr error) (code, message string) {
	scanner := bufio.NewScanner(bytes.NewReader(stderr))
	scanner.Buffer(make([]byte, 0, 64<<10), startChildOutputLimit)
	for scanner.Scan() {
		var line struct {
			Error *struct {
				Code    string `json:"code"`
				Message string `json:"message"`
			} `json:"error"`
		}
		if json.Unmarshal(scanner.Bytes(), &line) == nil && line.Error != nil && line.Error.Code != "" {
			code, message = line.Error.Code, line.Error.Message
		}
	}
	if code != "" && api.ValidIdentity(code) {
		return code, message
	}
	if runErr == nil {
		return "", ""
	}
	text := strings.TrimSpace(string(stderr))
	if text == "" {
		text = runErr.Error()
	}
	var exit *exec.ExitError
	if errors.As(runErr, &exit) {
		return "start_failed", text
	}
	return "start_not_finished", text
}

type limited struct {
	w *bytes.Buffer
	n int
}

func (l *limited) Write(p []byte) (int, error) {
	if room := l.n - l.w.Len(); room > 0 {
		l.w.Write(p[:min(len(p), room)])
	}
	return len(p), nil
}

func defaultStartExecutable() (string, error) {
	exe, err := os.Executable()
	if err != nil {
		return "", err
	}
	if resolved, err := filepath.EvalSymlinks(exe); err == nil {
		return resolved, nil
	}
	return exe, nil
}

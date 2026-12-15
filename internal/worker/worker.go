package worker

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log/slog"
	"os"
	"os/signal"
	"reflect"
	"runtime"
	"sync"
	"syscall"
	"time"

	"github.com/spf13/cobra"
	"github.com/spf13/pflag"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/process"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/statemachine/workerschedule"
	"github.com/dualface/kander/v2/internal/version"
)

const idleExit = 2 * time.Minute

type Options struct {
	Observe            func(context.Context, remote.Credential) api.AgentObservation
	Home               string
	HooksDir           string
	HookEventWait      time.Duration
	HookRetryInterval  time.Duration
	Tick               time.Duration
	IdleExit           time.Duration
	OutageSummary      time.Duration
	RenewBackoffCap    time.Duration
	After              func(time.Duration) <-chan time.Time
	LogWriter          *servicectl.LogWriter
	LogLimit           int64
	LogInterval        time.Duration
	Managed            bool
	AcceptOrders       bool
	ReclaimWorktrees   bool
	ReclaimInterval    time.Duration
	reclaimTask        func(*remote.Session, context.Context, string, remote.TaskWorktreeOptions) remote.TaskWorktreeReport
	openProject        func(context.Context, string, remote.ProjectRegistration) (*remote.Session, *config.Config, error)
	reclaimOpenTimeout time.Duration
	HostRescan         time.Duration
	HeartbeatWait      time.Duration
	StartExecutable    func() (string, error)
	ExitOnHandover     bool
	Logger             *slog.Logger
	Now                func() time.Time
	Version            func() string
	PID                func() int
	ResolveEnvironment EnvironmentResolver
	WatchEnvironment   EnvironmentWatcher
	EnvPoll            time.Duration
	WriteRecord        func(home string, r remote.WorkerRecord) error
	Stop               func(pid int) error
	Resolve            func(AgentAddress) (*Target, error)
	CreateRequestFile  func(body string) (*fs.TempDir, string, error)
	waitForAckPoll     func(context.Context, time.Time) bool
	Executable         func() (string, error)
	Identity           func(path string) (os.FileInfo, error)
	Probe              func(ctx context.Context, executable string) error
	Spawn              func(home, executable string) (Successor, error)
	Held               func(home string) (bool, error)
	ConfirmTimeout     time.Duration
	ConfirmPoll        time.Duration
}

type Prompt func(text string) error

type Target struct {
	Prompt Prompt
	Seen   func(context.Context, string) (bool, error)
	Window string
}

type AgentAddress struct {
	Window, Session string
}

var Resolve func(AgentAddress) (*Target, error)

var CreateRequestFile func(body string) (*fs.TempDir, string, error)

func NewCommand() *cobra.Command {
	c := &cobra.Command{
		Use:    "worker",
		Hidden: true,
		Args: func(c *cobra.Command, args []string) error {
			if err := command.Args(0, 0)(c, args); err != nil {
				return err
			}
			if err := command.NoJSON(); err != nil {
				return err
			}
			var given []string
			c.Flags().Visit(func(f *pflag.Flag) { given = append(given, f.Name) })
			if len(given) > 0 {
				return command.Usage("board.unknown_option", "--"+given[0])
			}
			return nil
		},
		RunE: func(*cobra.Command, []string) error { return command.Exit(run()) },
	}
	const description = "kander worker is a command Kander runs internally; it takes no arguments."
	c.SetHelpFunc(func(c *cobra.Command, _ []string) { fmt.Fprintln(c.OutOrStdout(), description) })
	c.SetUsageFunc(func(c *cobra.Command) error {
		_, err := fmt.Fprint(c.ErrOrStderr(), description)
		return err
	})
	return c
}

func run() int {
	home, err := remote.Home()
	if err != nil {
		fmt.Fprintln(os.Stderr, "kander worker:", err)
		return 1
	}
	config.BindEffectiveLanguage()
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM)
	defer stop()
	return runWorker(ctx, home, servicectl.NewLogWriter(os.Stderr))
}

func managedOptions(o Options, managed bool, goos string) Options {
	o.Managed = managed
	o.ExitOnHandover = managed && goos != "windows"
	o.AcceptOrders = managed
	o.ReclaimWorktrees = true
	return o
}

var (
	platformResolver = defaultResolver
	platformWatcher  = defaultWatcher
)

func runWorker(ctx context.Context, home string, logOut io.Writer) int {
	logger := slog.New(slog.NewJSONHandler(logOut, nil))
	logIgnoredConfig(logger)
	opts := Options{Home: home, Logger: logger, ResolveEnvironment: platformResolver(), WatchEnvironment: platformWatcher()}
	opts.LogWriter, _ = logOut.(*servicectl.LogWriter)
	err := Serve(ctx, managedOptions(opts, process.Managed(), runtime.GOOS))
	if errors.Is(err, ErrRunning) {
		return 0
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, "kander worker:", err)
		return 1
	}
	return 0
}

func logIgnoredConfig(logger *slog.Logger) {
	cfg, err := config.LoadScope(true)
	if err != nil {
		logger.Warn("the configuration could not be loaded; the settings this version ignores are not listed", "error", err)
		return
	}
	config.LogIgnored(logger, cfg)
}

var ErrRunning = errors.New("another worker is running")

func Serve(ctx context.Context, o Options) error {
	if o.Tick <= 0 {
		o.Tick = time.Second
	}
	if o.IdleExit <= 0 {
		o.IdleExit = idleExit
	}
	if o.Logger == nil {
		o.Logger = slog.Default()
	}
	if o.Now == nil {
		o.Now = time.Now
	}
	if o.Resolve == nil {
		o.Resolve = Resolve
	}
	if o.Version == nil {
		o.Version = version.String
	}
	if o.PID == nil {
		o.PID = os.Getpid
	}
	if o.WriteRecord == nil {
		o.WriteRecord = remote.WriteWorkerRecord
	}
	if o.HostRescan <= 0 {
		o.HostRescan = defaultHostRescan
	}
	if o.HeartbeatWait <= 0 {
		o.HeartbeatWait = defaultHeartbeatWait
	}
	if o.HookEventWait <= 0 {
		o.HookEventWait = defaultHookEventWait
	}
	if o.StartExecutable == nil {
		o.StartExecutable = defaultStartExecutable
	}
	if o.ReclaimInterval <= 0 {
		o.ReclaimInterval = defaultReclaimInterval
	}
	if o.EnvPoll <= 0 {
		o.EnvPoll = envPollInterval
	}
	o.defaultHandover()
	if err := os.MkdirAll(o.Home, 0o700); err != nil {
		return err
	}
	started := o.Now()
	lock := &workerLock{home: o.Home}
	if err := lock.acquire(ctx); err != nil {
		return err
	}
	defer lock.release()
	stopRequest := newStopWatch(o, started)
	defer stopRequest.finish()
	ctx, stop := context.WithCancel(ctx)
	defer stop()
	go stopRequest.watch(ctx, stop)
	w := newLoop(o)
	defer w.closeRequestFiles()
	self, err := newHandover(o)
	if err != nil {
		o.Logger.Warn("the executable of this worker cannot be identified; handover to a replaced binary is off", "error", err)
	}
	var env *environment
	if o.ResolveEnvironment != nil {
		env = newEnvironment(o, nativeEnvPlatform)
		w.env = env
		defer process.SetBaseEnvironment(nil)
	}
	recordedStart := o.Now()
	writeRecord := func() {
		record := remote.WorkerRecord{
			Version: o.Version(), PID: o.PID(), Executable: self.path(),
			Handover: self.enabled(), Managed: o.Managed, StartedAt: recordedStart,
		}
		if env != nil {
			env.describe(&record)
		}
		if err := o.WriteRecord(o.Home, record); err != nil {
			o.Logger.Error("worker record could not be written", "error", err)
			if err := remote.RemoveWorkerRecord(o.Home); err != nil {
				o.Logger.Error("the record of the earlier worker could not be removed", "error", err)
			}
		}
	}
	writeRecord()
	w.startLogCap(ctx)
	defer w.stopLogCap()
	o.Logger.Info("worker started", "version", o.Version(), "pid", o.PID(), "executable", self.path(), "managed", o.Managed)
	w.startRenewals(ctx)
	defer w.stopRenewals()
	w.startPolicyRefresh(ctx)
	defer w.stopPolicyRefresh()
	if env != nil {
		env.resolve(ctx)
		writeRecord()
		if ctx.Err() != nil {
			return nil
		}
		env.refresh.writeRecord = writeRecord
		defer process.OnLookPathMiss(env.missed)()
		env.startRefresh(ctx)
		defer env.stopRefresh()
	}
	w.startReclaim(ctx)
	defer w.stopReclaim()
	w.startHost(ctx)
	defer w.stopHost()
	w.startHooks(ctx)
	defer w.stopHooks()
	idleSince := o.Now()
	ticker := time.NewTicker(o.Tick)
	defer ticker.Stop()
	for {
		live, err := w.workRound(ctx)
		if err != nil {
			o.Logger.Error("worker pass failed", "error", err)
		}
		if live > 0 || o.Managed {
			idleSince = o.Now()
		} else if o.Now().Sub(idleSince) >= o.IdleExit {
			return nil
		}
		if ctx.Err() != nil {
			return nil
		}
		result, err := w.tryHandover(ctx, self, lock)
		if err != nil {
			return err
		}
		if result != handoverNone {
			return nil
		}
		select {
		case <-ctx.Done():
			return nil
		case <-ticker.C:
		}
	}
}

type loop struct {
	o            Options
	scan         func(home string) ([]remote.Credential, error)
	deliveries   map[credentialKey]*deliveryScope
	replays      map[credentialKey]*replayTable
	env          *environment
	instance     string
	hostStop     func()
	hooksStop    func()
	host         *hostAgent
	hooks        *hookAgent
	ackObservers sync.WaitGroup
	logCap       *renewals

	mu           sync.Mutex
	clients      map[string]*client.Client
	disconnected map[credentialKey]outage
	servers      map[string]*serverOutage
	serverLogs   map[string]*serverLogState
	owed         map[credentialKey]struct{}
	lostMarks    map[credentialKey]struct{}
	blocked      map[credentialKey]blockState
	renewing     *renewals

	policyHints map[policyProject]policyHint
	policyWake  chan struct{}
	policies    *renewals

	reclaiming     *renewals
	reclaimCursor  string
	reclaimWarned  map[string]time.Time
	reclaimOpening sync.Map
}

type outage struct {
	since, last, lastLog time.Time
	attempts             int
	reason               string
}

func newLoop(o Options) *loop {
	if o.CreateRequestFile == nil {
		o.CreateRequestFile = CreateRequestFile
	}
	if o.waitForAckPoll == nil {
		o.waitForAckPoll = waitForAckPoll
	}
	return &loop{
		o:             o,
		scan:          remote.Credentials,
		clients:       map[string]*client.Client{},
		disconnected:  map[credentialKey]outage{},
		servers:       map[string]*serverOutage{},
		serverLogs:    map[string]*serverLogState{},
		owed:          map[credentialKey]struct{}{},
		lostMarks:     map[credentialKey]struct{}{},
		blocked:       map[credentialKey]blockState{},
		deliveries:    map[credentialKey]*deliveryScope{},
		replays:       map[credentialKey]*replayTable{},
		policyHints:   map[policyProject]policyHint{},
		policyWake:    make(chan struct{}, 1),
		instance:      newWorkerID(),
		reclaimWarned: map[string]time.Time{},
	}
}

func (w *loop) client(c remote.Credential) (*client.Client, error) {
	key := c.ServerURL + "\x00" + c.ClientID
	w.mu.Lock()
	defer w.mu.Unlock()
	if existing, ok := w.clients[key]; ok {
		return existing, nil
	}
	cl, err := client.New(c.ServerURL, c.ClientID)
	if err != nil {
		return nil, err
	}
	cl.Retries = 0
	w.clients[key] = cl
	return cl, nil
}

func (w *loop) credentials() ([]remote.Credential, error) {
	all, err := w.scan(w.o.Home)
	if err == nil {
		return all, nil
	}
	w.o.Logger.Debug("credential scan retried", "error", err)
	return w.scan(w.o.Home)
}

func (w *loop) workRound(ctx context.Context) (int, error) {
	started := w.o.Now()
	w.expireRequestFiles(started)
	credentials, err := w.credentials()
	if err != nil {
		return 0, err
	}
	for i := range credentials {
		w.refreshGroupContext(&credentials[i])
	}
	w.forgetAbsent(credentials)
	stopped := map[credentialKey]struct{}{}
	budget := &resolveBudget{}
	live := 0
	for _, c := range credentials {
		w.stopMarked(ctx, stopped)
		key := keyOf(c)
		if _, done := stopped[key]; done {
			continue
		}
		if c.Lost {
			w.stopLost(ctx, w.o.Logger, c)
			continue
		}
		w.flushAcknowledgements(ctx, c)
		if !w.takeOwed(key) || w.work(ctx, c, budget) {
			live++
		}
	}
	w.stopMarked(ctx, stopped)
	w.warnSlow("work round exceeded the renewal interval", started, credentials)
	return live, nil
}

func (w *loop) refreshGroupContext(c *remote.Credential) {
	if c.ResourceKind != "group" {
		return
	}
	before := *c
	if err := remote.RefreshExecutionContext(w.o.Home, c); err != nil {
		w.o.Logger.Error("group execution context could not be read", "group", c.TaskID, "error", err)
	} else if reflect.DeepEqual(before, *c) {
		return
	} else if err := remote.WriteCredential(w.o.Home, *c); err != nil && !errors.Is(err, remote.ErrCredentialReleased) {
		w.o.Logger.Error("group execution context could not be saved", "group", c.TaskID, "error", err)
	}
}

func (w *loop) takeOwed(key credentialKey) bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	_, owed := w.owed[key]
	delete(w.owed, key)
	return owed
}

func (w *loop) forgetAbsent(credentials []remote.Credential) {
	present := make(map[credentialKey]struct{}, len(credentials))
	live := make(map[credentialKey]struct{}, len(credentials))
	for _, c := range credentials {
		present[keyOf(c)] = struct{}{}
		if !c.Lost {
			live[keyOf(c)] = struct{}{}
		}
	}
	w.forgetServers(credentials)
	w.forgetBlocks(live)
	for key := range w.deliveries {
		if _, ok := live[key]; !ok {
			w.closeDeliveryScope(key)
		}
	}
	for key := range w.replays {
		if _, ok := live[key]; !ok {
			w.forgetReplays(key)
		}
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	for key := range w.owed {
		if _, ok := present[key]; !ok {
			delete(w.owed, key)
		}
	}
	for key := range w.lostMarks {
		if _, ok := present[key]; !ok {
			delete(w.lostMarks, key)
		}
	}
	for key := range w.disconnected {
		if _, ok := present[key]; !ok {
			delete(w.disconnected, key)
		}
	}
}

func (w *loop) stopMarked(ctx context.Context, stopped map[credentialKey]struct{}) bool {
	w.mu.Lock()
	marks := w.lostMarks
	w.lostMarks = map[credentialKey]struct{}{}
	w.mu.Unlock()
	if len(marks) == 0 {
		return false
	}
	credentials, err := w.credentials()
	if err != nil {
		w.o.Logger.Error("lost credentials could not be read; their agents are stopped later", "error", err)
		w.mu.Lock()
		for key := range marks {
			w.lostMarks[key] = struct{}{}
		}
		w.mu.Unlock()
		return false
	}
	for _, c := range credentials {
		key := keyOf(c)
		if _, marked := marks[key]; !marked || !c.Lost {
			continue
		}
		w.refreshGroupContext(&c)
		w.stopLost(ctx, w.o.Logger, c)
		stopped[key] = struct{}{}
	}
	return true
}

func (w *loop) marksClear() bool {
	w.mu.Lock()
	defer w.mu.Unlock()
	return scheduleAllows(workerschedule.ClearMarks{Renewing: w.renewing != nil, Marked: len(w.lostMarks) > 0})
}

func (w *loop) warnSlow(msg string, started time.Time, credentials []remote.Credential) {
	interval := 15 * time.Second
	for i, c := range credentials {
		if i == 0 || renewInterval(c) < interval {
			interval = renewInterval(c)
		}
	}
	if duration := w.o.Now().Sub(started); duration > interval {
		w.o.Logger.Warn(msg, "duration", duration, "interval", interval, "credentials", len(credentials))
	}
}

func (w *loop) work(ctx context.Context, c remote.Credential, budget *resolveBudget) bool {
	log := w.credentialLog(c)
	cl, err := w.client(c)
	if err != nil {
		log.Warn("worker client unavailable", "error", err)
		return true
	}
	if c.ResourceKind == "integration" {
		return w.integrationWork(ctx, log, c)
	}
	project := cl.Project(c.ProjectID)
	observeCtx, stopObservation := context.WithTimeout(ctx, 2*time.Second)
	observation := w.observe(observeCtx, c)
	stopObservation()
	if observation.Status != "unknown" {
		if c.ResourceKind != "group" {
			observation.Reason = w.withBlockedSuffix(keyOf(c), observation.Reason)
		}
		reportCtx, stopReport := context.WithTimeout(ctx, 5*time.Second)
		var reportErr error
		if c.ResourceKind == "group" {
			_, reportErr = project.ObserveGroup(reportCtx, client.NewKey(), c.TaskID, observation, *c.Claim())
		} else {
			_, reportErr = project.ObserveAgent(reportCtx, client.NewKey(), c.TaskID, observation, *c.Claim())
		}
		stopReport()
		if reportErr != nil {
			log.Warn("agent observation report failed", "error", reportErr)
		}
		if c.ResourceKind == "group" && observation.Status == "stopped" {
			w.lose(log, c, "agent stopped: "+observation.Reason)
			return false
		}
	}
	if c.ResourceKind != "group" && observation.Status != "stopped" {
		w.deliver(ctx, log, project, &c, budget)
	}
	if err := remote.WriteCredential(w.o.Home, c); errors.Is(err, remote.ErrCredentialReleased) {
		log.Debug("claim released during the work step")
	} else if err != nil {
		log.Error("credential write failed", "error", err)
	}
	return true
}

func (w *loop) lose(log *slog.Logger, c remote.Credential, reason string) {
	if !w.markLost(log, c, reason) {
		return
	}
	c.Lost, c.LostReason = true, reason
	w.stopLost(context.Background(), log, c)
	w.mu.Lock()
	delete(w.lostMarks, keyOf(c))
	w.mu.Unlock()
}

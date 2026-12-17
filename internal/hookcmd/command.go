package hookcmd

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/hooks"
	"github.com/dualface/kander/v2/internal/install"
	"github.com/dualface/kander/v2/internal/remote"
	"github.com/dualface/kander/v2/internal/servicectl"
	"github.com/dualface/kander/v2/internal/svcinstall"
)

const (
	scopeAll    = "all"
	scopeWorker = "worker"
	scopeServer = "server"

	serverHookKey = "local"

	defaultReplayLimit = 100
	maxReplayLimit     = 1000
	hookOpTimeout      = 30 * time.Second
)

var (
	userHooksDir        = func() (string, error) { return hooks.UserHooksDir() }
	clientHomeDir       = remote.Home
	workerServiceActive = func(ctx context.Context, home string) (bool, error) {
		_, managed, err := svcinstall.ManagedForHome(ctx, svcinstall.KindWorker, home)
		return managed, err
	}
	hostInstallPolicy = install.CurrentHostInstallPolicy
	nowFunc           = time.Now
)

func NewCommand() *cobra.Command { return newCommand(os.Stdout, os.Stderr) }

func newCommand(out, diagnostics io.Writer) *cobra.Command {
	var (
		listScope string
		listData  string
	)
	listCmd := &cobra.Command{
		Use:  "list",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			scope, err := parseMultiScope(listScope)
			if err != nil {
				return err
			}
			return runList(scope, listData, out, diagnostics)
		},
	}
	listCmd.Flags().StringVar(&listScope, "scope", scopeAll, "")
	listCmd.Flags().StringVar(&listData, "data", "", "")

	var (
		showScope string
		showData  string
	)
	showCmd := &cobra.Command{
		Use:  "show <name>",
		Args: command.Args(1, 1),
		RunE: func(_ *cobra.Command, args []string) error {
			scope, err := parseOptionalSingleScope(showScope)
			if err != nil {
				return err
			}
			return runShow(args[0], scope, showData, out, diagnostics)
		},
	}
	showCmd.Flags().StringVar(&showScope, "scope", "", "")
	showCmd.Flags().StringVar(&showData, "data", "", "")

	var (
		checkScope string
		checkData  string
	)
	checkCmd := &cobra.Command{
		Use:  "check [<name>]",
		Args: command.Args(0, 1),
		RunE: func(_ *cobra.Command, args []string) error {
			scope, err := parseMultiScope(checkScope)
			if err != nil {
				return err
			}
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			return runCheck(name, scope, checkData, out, diagnostics)
		},
	}
	checkCmd.Flags().StringVar(&checkScope, "scope", scopeAll, "")
	checkCmd.Flags().StringVar(&checkData, "data", "", "")

	var (
		testOpts testOptions
	)
	testCmd := &cobra.Command{
		Use: "test <name>",
		Args: func(c *cobra.Command, args []string) error {
			if testOpts.schema {
				return command.SchemaUsage(c, args)
			}
			return command.Args(1, 1)(c, args)
		},
		PreRunE: func(c *cobra.Command, args []string) error {
			if testOpts.schema {
				return command.SchemaUsage(c, args)
			}
			return nil
		},
		RunE: func(c *cobra.Command, args []string) error {
			if testOpts.schema {
				return command.Exit(printHookTestSchema(out))
			}
			scope, err := parseOptionalSingleScope(testOpts.scope)
			if err != nil {
				return err
			}
			testOpts.scope = scope
			testOpts.name = args[0]
			testOpts.hasEventFile = c.Flags().Changed("event-file")
			testOpts.hasType = c.Flags().Changed("type")
			testOpts.hasEventFields = c.Flags().Changed("project") || c.Flags().Changed("task") || c.Flags().Changed("state") || c.Flags().Changed("prev-state")
			if err := validateTestOptions(testOpts); err != nil {
				return err
			}
			return runTest(testOpts, out, diagnostics)
		},
	}
	testCmd.Flags().StringVar(&testOpts.scope, "scope", "", "")
	testCmd.Flags().StringVar(&testOpts.dataDir, "data", "", "")
	testCmd.Flags().StringVar(&testOpts.eventFile, "event-file", "", "")
	testCmd.Flags().StringVar(&testOpts.eventType, "type", "", "")
	testCmd.Flags().StringVar(&testOpts.project, "project", "", "")
	testCmd.Flags().StringVar(&testOpts.task, "task", "", "")
	testCmd.Flags().StringVar(&testOpts.state, "state", "", "")
	testCmd.Flags().StringVar(&testOpts.prevState, "prev-state", "", "")
	testCmd.Flags().BoolVar(&testOpts.fire, "fire", false, "")
	testCmd.Flags().BoolVar(&testOpts.schema, "schema", false, "")

	var (
		delScope  string
		delData   string
		delStatus string
		delLimit  int
	)
	deliveriesCmd := &cobra.Command{
		Use:  "deliveries [<name>]",
		Args: command.Args(0, 1),
		RunE: func(_ *cobra.Command, args []string) error {
			scope, err := parseMultiScope(delScope)
			if err != nil {
				return err
			}
			if delLimit < 1 || delLimit > hooks.MaxDeliveryListLimit {
				return usageErrorf("hook.invalid_limit", delLimit, hooks.MaxDeliveryListLimit)
			}
			if delStatus != "" && !validDeliveryStatus(delStatus) {
				return usageErrorf("hook.invalid_status", delStatus)
			}
			name := ""
			if len(args) == 1 {
				name = args[0]
			}
			return runDeliveries(name, scope, delData, delStatus, delLimit, out, diagnostics)
		},
	}
	deliveriesCmd.Flags().StringVar(&delScope, "scope", scopeAll, "")
	deliveriesCmd.Flags().StringVar(&delData, "data", "", "")
	deliveriesCmd.Flags().StringVar(&delStatus, "status", "", "")
	deliveriesCmd.Flags().IntVar(&delLimit, "limit", hooks.DefaultDeliveryListLimit, "")

	var (
		retryHook  string
		retryDead  bool
		retryScope string
		retryData  string
	)
	retryCmd := &cobra.Command{
		Use:  "retry [<delivery-id>]",
		Args: command.Args(0, 1),
		RunE: func(c *cobra.Command, args []string) error {
			scope, err := parseOptionalSingleScope(retryScope)
			if err != nil {
				return err
			}
			opts, err := parseRetryOptions(args, retryHook, retryDead, c.Flags().Changed("hook"), scope, retryData)
			if err != nil {
				return err
			}
			return runRetry(opts, out, diagnostics)
		},
	}
	retryCmd.Flags().StringVar(&retryHook, "hook", "", "")
	retryCmd.Flags().BoolVar(&retryDead, "dead", false, "")
	retryCmd.Flags().StringVar(&retryScope, "scope", "", "")
	retryCmd.Flags().StringVar(&retryData, "data", "", "")

	var (
		replayEventID string
		replaySince   string
		replayUntil   string
		replayLimit   int
		replayScope   string
		replayServer  string
		replayData    string
	)
	replayCmd := &cobra.Command{
		Use:  "replay <name>",
		Args: command.Args(1, 1),
		RunE: func(c *cobra.Command, args []string) error {
			scope, err := parseOptionalSingleScope(replayScope)
			if err != nil {
				return err
			}
			opts, err := parseReplayOptions(args[0], replayEventID, replaySince, replayUntil, replayLimit, scope, replayServer, replayData, c.Flags().Changed("event-id"), c.Flags().Changed("since"), c.Flags().Changed("until"), c.Flags().Changed("server"))
			if err != nil {
				return err
			}
			return runReplay(opts, out, diagnostics)
		},
	}
	replayCmd.Flags().StringVar(&replayEventID, "event-id", "", "")
	replayCmd.Flags().StringVar(&replaySince, "since", "", "")
	replayCmd.Flags().StringVar(&replayUntil, "until", "", "")
	replayCmd.Flags().IntVar(&replayLimit, "limit", defaultReplayLimit, "")
	replayCmd.Flags().StringVar(&replayScope, "scope", "", "")
	replayCmd.Flags().StringVar(&replayServer, "server", "", "")
	replayCmd.Flags().StringVar(&replayData, "data", "", "")

	var (
		reloadScope string
		reloadData  string
	)
	reloadCmd := &cobra.Command{
		Use:  "reload",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error {
			scope, err := parseMultiScope(reloadScope)
			if err != nil {
				return err
			}
			return runReload(scope, reloadData, out, diagnostics)
		},
	}
	reloadCmd.Flags().StringVar(&reloadScope, "scope", scopeAll, "")
	reloadCmd.Flags().StringVar(&reloadData, "data", "", "")

	return command.Group("hook", listCmd, showCmd, checkCmd, testCmd, deliveriesCmd, retryCmd, replayCmd, reloadCmd)
}

func parseMultiScope(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case "", scopeAll:
		return scopeAll, nil
	case scopeWorker:
		return scopeWorker, nil
	case scopeServer:
		return scopeServer, nil
	default:
		return "", usageErrorf("hook.invalid_scope", raw)
	}
}

func parseOptionalSingleScope(raw string) (string, error) {
	switch strings.TrimSpace(raw) {
	case "":
		return "", nil
	case scopeWorker:
		return scopeWorker, nil
	case scopeServer:
		return scopeServer, nil
	default:
		return "", usageErrorf("hook.invalid_single_scope", raw)
	}
}

func validDeliveryStatus(status string) bool {
	switch status {
	case hooks.DeliveryStatusPending, hooks.DeliveryStatusRunning, hooks.DeliveryStatusRetryWait, hooks.DeliveryStatusSucceeded, hooks.DeliveryStatusDead:
		return true
	}
	return false
}

func usageErrorf(key string, args ...any) error {
	return &command.UsageError{Message: config.Text(key, args...)}
}

func fail(diagnostics io.Writer, err error) error {
	if command.JSON() {
		return command.Exit(command.Fail(err))
	}
	fmt.Fprintln(diagnostics, err)
	return command.Exit(1)
}

func failCoded(diagnostics io.Writer, code string, err error) error {
	if command.JSON() {
		return command.Exit(command.Fail(command.Coded(code, err)))
	}
	fmt.Fprintln(diagnostics, err)
	return command.Exit(1)
}

func resolveDataDir(explicit string) (string, error) {
	return servicectl.DataDir(explicit)
}

func fallbackServerURL() string {
	cfg, err := config.Load(false)
	if err != nil {
		return ""
	}
	return config.ServerURL(cfg)
}

func resolveOnlineServer(ctx context.Context, dataDir string) (api.ServerInfo, bool, error) {
	info, err := servicectl.ResolveLocalServer(ctx, dataDir, fallbackServerURL())
	if errors.Is(err, servicectl.ErrNoServer) {
		return api.ServerInfo{}, false, nil
	}
	if err != nil {
		return api.ServerInfo{}, false, err
	}
	return info, true, nil
}

func loadWorkerReports() ([]hooks.LoadReport, string, error) {
	dir, err := userHooksDir()
	if err != nil {
		return nil, "", err
	}
	reg := hooks.NewRegistry("", dir, hooks.LoadOptions{
		Role:           hooks.HostRoleWorker,
		AllowExecHooks: true,
	})
	return reg.Load(), dir, nil
}

type offlineServerRetentionPolicy struct {
	Schema         int    `json:"schema"`
	HooksDir       string `json:"hooks_dir,omitempty"`
	HooksAllowExec bool   `json:"hooks_allow_exec,omitempty"`
}

func resolveOfflineServerHooksConfig(dataDir string) (hooksRoot, hooksDir string, allowExec bool, err error) {
	hooksRoot = dataDir
	hooksDir = filepath.Join(dataDir, hooks.HooksDirName)
	allowExec = true
	data, found, readErr := fs.ReadRegularFileIfExists(dataDir, filepath.Join(dataDir, "event-retention.json"))
	if readErr != nil {
		return "", "", false, readErr
	}
	if !found {
		return hooksRoot, hooksDir, allowExec, nil
	}
	var policy offlineServerRetentionPolicy
	if err := json.Unmarshal(data, &policy); err != nil {
		return "", "", false, err
	}
	if policy.Schema != 1 {
		return "", "", false, fmt.Errorf("unsupported event-retention.json schema %d", policy.Schema)
	}
	if custom := strings.TrimSpace(policy.HooksDir); custom != "" {
		hooksDir = filepath.Clean(custom)
		hooksRoot = hooksDir
	}
	allowExec = policy.HooksAllowExec
	return hooksRoot, hooksDir, allowExec, nil
}

func loadOfflineServerReports(dataDir string) ([]hooks.LoadReport, string, error) {
	hooksRoot, hooksDir, allowExec, err := resolveOfflineServerHooksConfig(dataDir)
	if err != nil {
		return nil, "", err
	}
	reg := hooks.NewRegistry(hooksRoot, hooksDir, hooks.LoadOptions{
		Role:           hooks.HostRoleServer,
		AllowExecHooks: allowExec,
	})
	return reg.Load(), hooksDir, nil
}

func loadServerReports(dataDir string) ([]hooks.LoadReport, string) {
	reps, dir, err := loadOfflineServerReports(dataDir)
	if err != nil {
		fallbackDir := filepath.Join(dataDir, hooks.HooksDirName)
		reg := hooks.NewRegistry(dataDir, fallbackDir, hooks.LoadOptions{
			Role:           hooks.HostRoleServer,
			AllowExecHooks: true,
		})
		return reg.Load(), fallbackDir
	}
	return reps, dir
}

func findReport(reports []hooks.LoadReport, name string) (hooks.LoadReport, bool) {
	for _, rep := range reports {
		if rep.Name == name {
			return rep, true
		}
	}
	return hooks.LoadReport{}, false
}

type resolvedHook struct {
	scope         string
	online        bool
	report        hooks.LoadReport
	onlineSummary *api.ServerHookSummary
}

func loadOnlineServerHook(ctx context.Context, dataDir, name string) (api.ServerHookSummary, bool, bool, error) {
	info, online, err := resolveOnlineServer(ctx, dataDir)
	if err != nil || !online {
		return api.ServerHookSummary{}, false, false, err
	}
	list, err := servicectl.Hooks(ctx, info)
	if err != nil {
		return api.ServerHookSummary{}, true, false, err
	}
	for _, item := range list.Hooks {
		if item.Name == name {
			return item, true, true, nil
		}
	}
	return api.ServerHookSummary{}, true, false, nil
}

func reportFromOnlineSummary(item api.ServerHookSummary) hooks.LoadReport {
	rep := hooks.LoadReport{
		Name:        item.Name,
		DisplayName: item.DisplayName,
		Path:        item.Path,
		Mode:        item.Mode,
		Enabled:     item.Enabled,
		Active:      item.Active,
	}
	if item.Error != "" {
		rep.Err = errors.New(item.Error)
		return rep
	}
	if item.Path != "" {
		defDir := filepath.Dir(item.Path)
		data, err := fs.ReadRegularFile(defDir, item.Path)
		if err != nil {
			rep.Err = err
			return rep
		}
		def, parseErr := hooks.ParseDefinition(item.Path, item.Name, defDir, data, hooks.LoadOptions{
			Role:           hooks.HostRoleServer,
			AllowExecHooks: item.Mode == hooks.ModeExec && item.Active,
		})
		if parseErr != nil {
			rep.Err = parseErr
			return rep
		}
		cloned := def.Clone()
		rep.Def = &cloned
	}
	return rep
}

func resolveNamedHook(ctx context.Context, name, scope, dataDir string) (resolvedHook, error) {
	switch scope {
	case scopeWorker:
		reps, _, loadErr := loadWorkerReports()
		if loadErr != nil {
			return resolvedHook{}, loadErr
		}
		found, ok := findReport(reps, name)
		if !ok {
			return resolvedHook{}, errors.New(config.Text("hook.not_found_in_scope", name, scopeWorker))
		}
		return resolvedHook{scope: scopeWorker, report: found}, nil
	case scopeServer:
		summary, online, foundOnline, err := loadOnlineServerHook(ctx, dataDir, name)
		if err != nil {
			return resolvedHook{}, err
		}
		if online {
			if !foundOnline {
				return resolvedHook{}, errors.New(config.Text("hook.not_found_in_scope", name, scopeServer))
			}
			s := summary
			return resolvedHook{
				scope:         scopeServer,
				online:        true,
				report:        reportFromOnlineSummary(summary),
				onlineSummary: &s,
			}, nil
		}
		reps, _ := loadServerReports(dataDir)
		found, ok := findReport(reps, name)
		if !ok {
			return resolvedHook{}, errors.New(config.Text("hook.not_found_in_scope", name, scopeServer))
		}
		return resolvedHook{scope: scopeServer, report: found}, nil
	default:
		workerReps, _, loadErr := loadWorkerReports()
		if loadErr != nil {
			return resolvedHook{}, loadErr
		}
		wRep, wOK := findReport(workerReps, name)

		var (
			sOK  bool
			sRes resolvedHook
		)
		summary, online, foundOnline, err := loadOnlineServerHook(ctx, dataDir, name)
		if err != nil {
			return resolvedHook{}, err
		}
		if online {
			if foundOnline {
				s := summary
				sOK = true
				sRes = resolvedHook{
					scope:         scopeServer,
					online:        true,
					report:        reportFromOnlineSummary(summary),
					onlineSummary: &s,
				}
			}
		} else {
			serverReps, _ := loadServerReports(dataDir)
			if sRep, ok := findReport(serverReps, name); ok {
				sOK = true
				sRes = resolvedHook{scope: scopeServer, report: sRep}
			}
		}

		switch {
		case wOK && sOK:
			return resolvedHook{}, usageErrorf("hook.ambiguous_scope", name)
		case wOK:
			return resolvedHook{scope: scopeWorker, report: wRep}, nil
		case sOK:
			return sRes, nil
		default:
			return resolvedHook{}, errors.New(config.Text("hook.not_found", name))
		}
	}
}

func acquireServerLockNoWait(dataDir string) (func() error, bool, error) {
	exists, err := fs.DirectoryExists(filepath.Dir(dataDir), dataDir)
	if err != nil {
		return nil, false, err
	}
	if !exists {
		return nil, false, errors.New(config.Text("hook.server_data_missing", dataDir))
	}
	file, err := fs.OpenLockFile(dataDir, filepath.Join(dataDir, servicectl.DataLockName))
	if err != nil {
		return nil, false, err
	}
	lock, held, err := fs.TryLockExclusive(file)
	if err != nil {
		_ = file.Close()
		return nil, false, err
	}
	if !held {
		_ = file.Close()
		return nil, false, nil
	}
	return func() error {
		return errors.Join(lock.Unlock(), file.Close())
	}, true, nil
}

func parsePositiveInt64(raw string) (int64, error) {
	v, err := strconv.ParseInt(strings.TrimSpace(raw), 10, 64)
	if err != nil || v <= 0 {
		return 0, fmt.Errorf("invalid id %q", raw)
	}
	return v, nil
}

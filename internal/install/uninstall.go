package install

import (
	"context"
	"errors"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strconv"
	"strings"
	"time"

	"github.com/spf13/cobra"

	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
)

type UninstallAction int

const (
	UninstallEdit UninstallAction = iota
	UninstallRemove
	UninstallKeep
	UninstallStop
	UninstallSkip
	UninstallUnregister
)

var uninstallActionNames = map[UninstallAction]string{
	UninstallEdit: "edit", UninstallRemove: "remove", UninstallKeep: "keep", UninstallStop: "stop", UninstallSkip: "skip",
	UninstallUnregister: "unregister",
}

type UninstallItem struct {
	Action         UninstallAction
	Path           string
	Reason         string
	content        []byte
	rules          bool
	skillDigest    string
	verifiedDigest string
	updateLock     os.FileInfo
	failed         bool
	process        *UninstallProcess
	service        *UninstallService
}

type UninstallPlan struct {
	Paths     config.InstallPaths
	Services  []UninstallItem
	Processes []UninstallItem
	Items     []UninstallItem
	Dirs      []string
	Binary    []UninstallItem
	Kept      []UninstallItem
	Leases    []UninstallLease

	clientHome, serverDataDir string
}

var (
	uninstallPromptIn  io.Reader = os.Stdin
	uninstallPromptOut io.Writer = os.Stderr
	uninstallTerminal            = func() bool { return isTTY(os.Stdin) && isTTY(os.Stderr) }
)

func NewUninstallCommand() *cobra.Command {
	var yes bool
	c := &cobra.Command{
		Use:  "uninstall",
		Args: command.Args(0, 0),
		RunE: func(*cobra.Command, []string) error { return command.Exit(runUninstall(yes)) },
	}
	c.Flags().BoolVar(&yes, "yes", false, "")
	return c
}

func runUninstall(yes bool) int {
	if command.JSON() && !yes {
		return command.FailStatus(2, command.Interactive(config.Text("install.uninstall_requires_yes")))
	}
	paths, err := config.CurrentInstallPaths()
	if err != nil {
		return command.Fail(err)
	}
	ctx := context.Background()
	plan := PlanUninstall(ctx, paths)
	if command.JSON() {
		return uninstallJSON(ctx, &plan)
	}
	printUninstallPlan(os.Stdout, plan)
	if !yes {
		if !uninstallTerminal() {
			fmt.Fprintln(os.Stderr, config.Text("install.uninstall_requires_yes"))
			return 2
		}
		confirmed, err := readYesNo(uninstallPromptIn, uninstallPromptOut, config.Text("install.uninstall_question"))
		if err != nil {
			fmt.Fprintln(os.Stderr, "kander:", err)
			return 1
		}
		if !confirmed {
			fmt.Fprintln(os.Stderr, config.Text("install.uninstall_cancelled"))
			return 1
		}
	}
	failed := ApplyUninstall(ctx, plan, os.Stdout)
	printUninstallKept(os.Stdout, plan)
	if failed != nil {
		fmt.Fprintln(os.Stderr, config.Text("install.uninstall_failed", failed))
		return 1
	}
	return 0
}

type uninstallItem struct {
	Action  string `json:"action"`
	Path    string `json:"path,omitempty"`
	Process string `json:"process,omitempty"`
	Service string `json:"service,omitempty"`
	PID     int    `json:"pid,omitzero"`
	Reason  string `json:"reason,omitempty"`
}

func uninstallJSON(ctx context.Context, plan *UninstallPlan) int {
	outcomes, failed := applyUninstall(ctx, *plan, io.Discard)
	var items []uninstallItem
	for _, group := range [][]UninstallItem{plan.Services, plan.Processes, plan.Items, plan.Binary, outcomes, plan.Kept} {
		for _, item := range group {
			entry := uninstallItem{Action: uninstallActionNames[item.Action], Path: item.Path, Reason: item.Reason}
			if item.process != nil {
				entry.Path, entry.Process, entry.PID = "", item.Path, item.process.PID
			}
			if item.service != nil && item.Action == UninstallUnregister {
				entry.Path, entry.Service = item.service.Location, item.service.Kind
			}
			items = append(items, entry)
		}
	}
	var failures []string
	status := 0
	if failed != nil {
		failures, status = strings.Split(failed.Error(), "\n"), 1
	}
	return command.ResultStatus(struct {
		Mode     string           `json:"mode"`
		RulesDir string           `json:"rules_dir"`
		Items    []uninstallItem  `json:"items"`
		Leases   []UninstallLease `json:"leases"`
		Failures []string         `json:"failures"`
	}{"global", plan.Paths.RulesDir, items, nonNil(plan.Leases), nonNil(failures)}, status)
}

func nonNil[T any](values []T) []T {
	if values == nil {
		return []T{}
	}
	return values
}

func PlanUninstall(ctx context.Context, paths config.InstallPaths) UninstallPlan {
	plan := UninstallPlan{Paths: paths}
	plan.planServices(ctx)
	plan.planBackground(ctx)
	legacy := planLegacyAgentCleanup(paths)
	plan.Items = append(plan.Items, legacy.GlobalItems...)
	plan.Items = append(plan.Items, legacy.ExtensionItems...)
	items, dirs := planRulesDirRemoval(paths.RulesDir)
	plan.Items = append(plan.Items, items...)
	plan.Dirs = dirs
	plan.Items = append(plan.Items, legacy.SkillItems...)
	plan.Dirs = append(plan.Dirs, legacy.SkillDirs...)
	plan.Binary = planBinaryRemoval(paths)
	plan.Kept = plan.keptDirectories()
	return plan
}

func (plan UninstallPlan) keptDirectories() []UninstallItem {
	var kept []UninstallItem
	add := func(path, key string) {
		if path != "" {
			kept = append(kept, UninstallItem{Action: UninstallKeep, Path: path, Reason: config.Text(key)})
		}
	}
	if plan.Paths.ConfigPath != "" {
		add(filepath.Dir(plan.Paths.ConfigPath), "install.uninstall_keep_config")
	}
	add(plan.Paths.ShareDir, "install.uninstall_keep_share")
	if plan.Paths.ShareDir == "" || !within(plan.clientHome, plan.Paths.ShareDir) {
		add(plan.clientHome, "install.uninstall_keep_client")
	}
	add(plan.serverDataDir, "install.uninstall_keep_server")
	return kept
}

const uninstallStopBudget = 2 * time.Minute

func ApplyUninstall(ctx context.Context, plan UninstallPlan, out io.Writer) error {
	_, err := applyUninstall(ctx, plan, out)
	return err
}

func applyUninstall(ctx context.Context, plan UninstallPlan, out io.Writer) ([]UninstallItem, error) {
	if err := verifySkillItems(plan.Items); err != nil {
		return nil, err
	}
	release, err := holdUninstallUpdateLock(plan.Binary)
	if err != nil {
		return nil, err
	}
	if release != nil {
		defer release()
	}
	stopCtx, cancel := context.WithTimeout(ctx, uninstallStopBudget)
	failed := unregisterServices(stopCtx, plan.Services, out)
	failed = errors.Join(failed, stopProcesses(stopCtx, plan.Processes, out))
	cancel()
	applied, err := applyUninstallItems(plan.Items, out)
	if err != nil && errors.Is(err, errSkillRemoval) {
		return nil, errors.Join(failed, err)
	}
	failed = errors.Join(failed, err)
	if applied.removedRules > 0 {
		fmt.Fprintln(out, config.Text("install.uninstall_rules_removed", applied.removedRules, plan.Paths.RulesDir))
	}
	failed = errors.Join(failed, removeEmptyDirs(plan.Dirs))
	var outcomes []UninstallItem
	for _, item := range plan.Binary {
		if item.Action != UninstallRemove {
			continue
		}
		if item.updateLock != nil {
			if release != nil {
				failed = errors.Join(failed, removeUpdateLock(item, release, out))
			}
			continue
		}
		outcome, err := removeBinary(item, out)
		if err != nil {
			failed = joinFailure(failed, item.Path, err)
			break
		}
		if outcome != nil {
			outcomes = append(outcomes, *outcome)
		}
	}
	return outcomes, failed
}

func printUninstallPlan(out io.Writer, plan UninstallPlan) {
	fmt.Fprintln(out, config.Text("install.uninstall_plan_global"))
	for _, item := range plan.Services {
		if item.Action == UninstallUnregister {
			fmt.Fprintln(out, config.Text("install.uninstall_plan_unregister", item.service.Kind, item.Path))
		}
	}
	for _, item := range plan.Processes {
		if item.Action == UninstallStop {
			fmt.Fprintln(out, config.Text("install.uninstall_plan_stop", item.Path))
		}
	}
	rulesFiles := 0
	for _, item := range append(append([]UninstallItem{}, plan.Items...), plan.Binary...) {
		switch item.Action {
		case UninstallEdit:
			fmt.Fprintln(out, config.Text("install.uninstall_plan_edit", item.Path))
		case UninstallRemove:
			if item.rules {
				rulesFiles++
			}
			fmt.Fprintln(out, config.Text("install.uninstall_plan_remove", item.Path))
		}
	}
	if rulesFiles > 0 {
		fmt.Fprintln(out, config.Text("install.uninstall_plan_rules", rulesFiles, plan.Paths.RulesDir))
	}
	printAction := func(action UninstallAction, key string, groups ...[]UninstallItem) {
		for _, group := range groups {
			for _, item := range group {
				if item.Action == action {
					fmt.Fprintln(out, config.Text(key, item.Path, item.Reason))
				}
			}
		}
	}
	printAction(UninstallSkip, "install.uninstall_plan_skip", plan.Services, plan.Processes, plan.Binary)
	printAction(UninstallKeep, "install.uninstall_plan_keep", plan.Items, plan.Binary, plan.Kept)
	printLeases(out, plan.Leases)
	fmt.Fprintln(out, config.Text("install.uninstall_kept_repositories"))
}

func printUninstallKept(out io.Writer, plan UninstallPlan) {
	fmt.Fprintln(out, config.Text("install.uninstall_kept"))
	for _, item := range plan.Kept {
		fmt.Fprintln(out, config.Text("install.uninstall_plan_keep", item.Path, item.Reason))
	}
	fmt.Fprintln(out, config.Text("install.uninstall_kept_repositories"))
}

type UninstallProcess struct {
	Kind   string
	PID    int
	Where  string
	Stop   func(ctx context.Context) error
	Reason string
}

const (
	UninstallServer = "server"
	UninstallWorker = "worker"
)

type UninstallLease struct {
	ProjectID  string `json:"project_id"`
	TaskID     string `json:"task_id"`
	Kind       string `json:"kind"`
	Generation uint64 `json:"generation"`
	AgentPID   int    `json:"agent_pid,omitzero"`
}

type UninstallBackground struct {
	Processes     []UninstallProcess
	Leases        []UninstallLease
	ClientHome    string
	ServerDataDir string
	Err           error
}

var inspectUninstallBackground func(ctx context.Context) UninstallBackground

func RegisterUninstallBackground(inspect func(ctx context.Context) UninstallBackground) {
	inspectUninstallBackground = inspect
}

func (plan *UninstallPlan) planBackground(ctx context.Context) {
	if inspectUninstallBackground == nil {
		return
	}
	found := inspectUninstallBackground(ctx)
	plan.Leases = found.Leases
	plan.clientHome, plan.serverDataDir = found.ClientHome, found.ServerDataDir
	if found.Err != nil {
		plan.Processes = append(plan.Processes, UninstallItem{Action: UninstallSkip, Path: config.Text("install.uninstall_background"), Reason: found.Err.Error(), process: &UninstallProcess{}})
	}
	for _, p := range found.Processes {
		item := UninstallItem{Action: UninstallStop, Path: processText(p), Reason: p.Reason, process: &p}
		if p.Stop == nil {
			item.Action = UninstallSkip
		}
		plan.Processes = append(plan.Processes, item)
	}
}

func processText(p UninstallProcess) string {
	pid := config.Text("install.uninstall_pid_unknown")
	if p.PID > 0 {
		pid = strconv.Itoa(p.PID)
	}
	if p.Kind == UninstallServer {
		return config.Text("install.uninstall_process_server", p.Where, pid)
	}
	return config.Text("install.uninstall_process_worker", p.Where, pid)
}

func runUninstallAction(items []UninstallItem, action UninstallAction, out io.Writer, run func(UninstallItem) (okText, failText string, err error)) error {
	var failed error
	for _, item := range items {
		if item.Action != action {
			continue
		}
		okText, failText, err := run(item)
		if err != nil {
			fmt.Fprintln(out, failText)
			failed = joinFailure(failed, item.Path, err)
			continue
		}
		fmt.Fprintln(out, okText)
	}
	return failed
}

func stopProcesses(ctx context.Context, items []UninstallItem, out io.Writer) error {
	return runUninstallAction(items, UninstallStop, out, func(item UninstallItem) (string, string, error) {
		if err := item.process.Stop(ctx); err != nil {
			return "", config.Text("install.uninstall_stop_failed", item.Path, err), err
		}
		return config.Text("install.uninstall_stopped", item.Path), "", nil
	})
}

func printLeases(out io.Writer, leases []UninstallLease) {
	if len(leases) == 0 {
		return
	}
	fmt.Fprintln(out, config.Text("install.uninstall_leases"))
	for _, lease := range leases {
		if lease.AgentPID > 0 {
			fmt.Fprintln(out, config.Text("install.uninstall_lease_agent", lease.ProjectID, lease.TaskID, lease.Generation, lease.Kind, lease.AgentPID))
			continue
		}
		fmt.Fprintln(out, config.Text("install.uninstall_lease", lease.ProjectID, lease.TaskID, lease.Generation, lease.Kind))
	}
	fmt.Fprintln(out, config.Text("install.uninstall_lease_impact"))
}

type UninstallService struct {
	Kind       string
	Location   string
	Unregister func(ctx context.Context) error
}

var inspectUninstallServices func(ctx context.Context) ([]UninstallService, error)

func RegisterUninstallServices(inspect func(ctx context.Context) ([]UninstallService, error)) {
	inspectUninstallServices = inspect
}

func (plan *UninstallPlan) planServices(ctx context.Context) {
	if inspectUninstallServices == nil {
		return
	}
	services, err := inspectUninstallServices(ctx)
	if err != nil {
		plan.Services = append(plan.Services, UninstallItem{Action: UninstallSkip, Path: config.Text("install.uninstall_services"), Reason: err.Error(), service: &UninstallService{}})
	}
	for _, s := range services {
		plan.Services = append(plan.Services, UninstallItem{Action: UninstallUnregister, Path: s.Location, service: &s})
	}
}

func unregisterServices(ctx context.Context, items []UninstallItem, out io.Writer) error {
	return runUninstallAction(items, UninstallUnregister, out, func(item UninstallItem) (string, string, error) {
		if err := item.service.Unregister(ctx); err != nil {
			return "", config.Text("install.uninstall_unregister_failed", item.service.Kind, item.Path, err), err
		}
		return config.Text("install.uninstall_unregistered", item.service.Kind, item.Path), "", nil
	})
}

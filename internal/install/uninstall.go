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

// UninstallAction is what kander uninstall does with one path or process.
type UninstallAction int

const (
	// UninstallEdit rewrites an agent rules file without its Kander load commands.
	UninstallEdit UninstallAction = iota
	// UninstallRemove deletes a file Kander owns.
	UninstallRemove
	// UninstallKeep leaves a path in place and reports why.
	UninstallKeep
	// UninstallStop stops a local background process.
	UninstallStop
	// UninstallSkip leaves an object to its owner: a binary a package manager installed, or a
	// process uninstall cannot stop. The reason says what to do instead.
	UninstallSkip
	// UninstallUnregister stops a managed service and removes its definition.
	UninstallUnregister
)

// uninstallActionNames are the action values of the --json result.
var uninstallActionNames = map[UninstallAction]string{
	UninstallEdit: "edit", UninstallRemove: "remove", UninstallKeep: "keep", UninstallStop: "stop", UninstallSkip: "skip",
	UninstallUnregister: "unregister",
}

// UninstallItem is one planned path of kander uninstall.
type UninstallItem struct {
	Action UninstallAction
	// Path is the file, or the description of a process.
	Path string
	// Reason explains a kept or skipped object.
	Reason  string
	content []byte
	// rules marks a file of the rules directory, which the plan lists as one count.
	rules       bool
	skillDigest string
	// failed marks a kept path whose inspection failed, so the global injection cleanup
	// cannot tell whether Kander content remains there.
	failed bool
	// process is the process an UninstallStop item stops.
	process *UninstallProcess
	// service is the service an UninstallUnregister item unregisters.
	service *UninstallService
}

// UninstallPlan is everything kander uninstall stops, removes, edits, and keeps, computed before
// anything changes.
type UninstallPlan struct {
	Paths config.InstallPaths
	// Services are the managed services, unregistered first so that no service manager starts
	// a process again.
	Services []UninstallItem
	// Processes are the local server and worker, stopped next.
	Processes []UninstallItem
	// Items are the agent files and the rules directory.
	Items []UninstallItem
	// Dirs lists rules and managed skill directories, children before parents, to remove if empty.
	Dirs []string
	// Binary is the global entry, removed last, or why it stays.
	Binary []UninstallItem
	// Kept are the data directories uninstall never deletes.
	Kept []UninstallItem
	// Leases are the unreleased execution credentials of this host.
	Leases []UninstallLease

	clientHome, serverDataDir string
}

var (
	uninstallPromptIn  io.Reader = os.Stdin
	uninstallPromptOut io.Writer = os.Stderr
	uninstallTerminal            = func() bool { return isTTY(os.Stdin) && isTTY(os.Stderr) }
)

// NewUninstallCommand builds kander uninstall.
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

// uninstallItem is one planned object in the result of kander uninstall.
type uninstallItem struct {
	Action  string `json:"action"`
	Path    string `json:"path,omitempty"`
	Process string `json:"process,omitempty"`
	Service string `json:"service,omitempty"`
	PID     int    `json:"pid,omitzero"`
	Reason  string `json:"reason,omitempty"`
}

// uninstallJSON applies the plan without a prompt, which --yes already answered, and returns
// what it covered. A failed step still returns the result, with exit status 1.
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

// PlanUninstall lists what kander uninstall would change, without writing. It reuses
// planLegacyAgentCleanup for the global rules files, retired pi rules extension, and
// bundled kander-leader skills, then adds the rules root and the global binary.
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

// keptDirectories lists the data directories uninstall keeps: the configuration directory, the
// share directory, the client home when it lives elsewhere, and the server data directory.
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

// uninstallStopBudget bounds the stop of every process together.
const uninstallStopBudget = 2 * time.Minute

// ApplyUninstall stops the local processes, then edits and removes the agent files and the rules
// directory, removes empty managed directories, and deletes the global entry last. A failed step
// is reported and the others go on; the joined failures are returned. A failed skill removal
// keeps the binary, so a later run can finish the skill bundle.
func ApplyUninstall(ctx context.Context, plan UninstallPlan, out io.Writer) error {
	_, err := applyUninstall(ctx, plan, out)
	return err
}

// applyUninstall is ApplyUninstall that also returns the outcomes the plan could not name in
// advance: the global entry renamed aside on Windows, deleted by a helper or left behind.
func applyUninstall(ctx context.Context, plan UninstallPlan, out io.Writer) ([]UninstallItem, error) {
	// A user can edit a skill while the confirmation prompt is open. Recheck
	// the whole preview before removing any of its interdependent documents.
	if err := verifySkillItems(plan.Items); err != nil {
		return nil, err
	}
	stopCtx, cancel := context.WithTimeout(ctx, uninstallStopBudget)
	failed := unregisterServices(stopCtx, plan.Services, out)
	failed = errors.Join(failed, stopProcesses(stopCtx, plan.Processes, out))
	cancel()
	removedRules, _, err := applyUninstallItems(plan.Items, out)
	if err != nil && errors.Is(err, errSkillRemoval) {
		return nil, errors.Join(failed, err)
	}
	failed = errors.Join(failed, err)
	if removedRules > 0 {
		fmt.Fprintln(out, config.Text("install.uninstall_rules_removed", removedRules, plan.Paths.RulesDir))
	}
	failed = errors.Join(failed, removeEmptyDirs(plan.Dirs))
	var outcomes []UninstallItem
	for _, item := range plan.Binary {
		if item.Action != UninstallRemove {
			continue
		}
		outcome, err := removeBinary(item, out)
		if err != nil {
			failed = joinFailure(failed, item.Path, err)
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

// printUninstallKept ends the output with what stays: the data directories, and what kander
// init and the task flow committed or created in the repositories.
func printUninstallKept(out io.Writer, plan UninstallPlan) {
	fmt.Fprintln(out, config.Text("install.uninstall_kept"))
	for _, item := range plan.Kept {
		fmt.Fprintln(out, config.Text("install.uninstall_plan_keep", item.Path, item.Reason))
	}
	fmt.Fprintln(out, config.Text("install.uninstall_kept_repositories"))
}

// UninstallProcess is one local background process of this host that kander uninstall stops.
type UninstallProcess struct {
	// Kind is UninstallServer or UninstallWorker.
	Kind string
	// PID is the operating system process ID; 0 when it is not known.
	PID int
	// Where is the URL of a server, or the client home of a worker.
	Where string
	// Stop stops the process. Nil means it cannot be stopped; Reason says why.
	Stop   func(ctx context.Context) error
	Reason string
}

// The kinds of UninstallProcess.
const (
	UninstallServer = "server"
	UninstallWorker = "worker"
)

// UninstallLease is one execution credential of this host that is neither released nor lost.
// Its lease is not renewed while no worker runs.
type UninstallLease struct {
	ProjectID string `json:"project_id"`
	TaskID    string `json:"task_id"`
	// Kind is the resource of the claim: task, group, or integration.
	Kind       string `json:"kind"`
	Generation uint64 `json:"generation"`
	// AgentPID is the managed agent of the execution; 0 when the claim was taken by hand.
	AgentPID int `json:"agent_pid,omitzero"`
}

// UninstallBackground is what a read-only look at the local server and worker found.
type UninstallBackground struct {
	Processes []UninstallProcess
	Leases    []UninstallLease
	// ClientHome and ServerDataDir are data directories uninstall keeps.
	ClientHome    string
	ServerDataDir string
	// Err joins the inspections that failed; each is reported and nothing is stopped for it.
	Err error
}

// inspectUninstallBackground is the inspection of the local background processes. The remote
// package registers it, because it owns the client home and this package cannot import it; a
// binary without it stops nothing.
var inspectUninstallBackground func(ctx context.Context) UninstallBackground

// RegisterUninstallBackground sets the inspection kander uninstall uses to find the local server,
// the worker, and the leases of this host. The inspection never changes anything; only the Stop
// functions it returns do.
func RegisterUninstallBackground(inspect func(ctx context.Context) UninstallBackground) {
	inspectUninstallBackground = inspect
}

// planBackground adds the processes to stop and the leases to report to the plan.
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

// processText describes a process for the plan and the result.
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

// runUninstallAction invokes fn on each item matching action, printing okKey/failKey and joining errors.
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

// stopProcesses stops every planned process in order. A failure is reported and the rest go on.
func stopProcesses(ctx context.Context, items []UninstallItem, out io.Writer) error {
	return runUninstallAction(items, UninstallStop, out, func(item UninstallItem) (string, string, error) {
		if err := item.process.Stop(ctx); err != nil {
			return "", config.Text("install.uninstall_stop_failed", item.Path, err), err
		}
		return config.Text("install.uninstall_stopped", item.Path), "", nil
	})
}

// printLeases lists the leases of this host and what uninstalling means for them.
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

// UninstallService is one managed service of this host: a definition kander service install
// registered with the service manager.
type UninstallService struct {
	// Kind is UninstallServer or UninstallWorker.
	Kind string
	// Location is the definition file, or the name of the scheduled task.
	Location string
	// Unregister stops the service and removes its definition.
	Unregister func(ctx context.Context) error
}

// inspectUninstallServices finds the managed services. The package that owns kander service
// registers it; a binary without it unregisters nothing.
var inspectUninstallServices func(ctx context.Context) ([]UninstallService, error)

// RegisterUninstallServices sets the inspection kander uninstall uses to find the managed
// services. The inspection never changes anything; only the Unregister functions do.
func RegisterUninstallServices(inspect func(ctx context.Context) ([]UninstallService, error)) {
	inspectUninstallServices = inspect
}

// planServices adds the managed services to unregister to the plan.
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

// unregisterServices unregisters every planned service. A failure is reported and the rest go on.
func unregisterServices(ctx context.Context, items []UninstallItem, out io.Writer) error {
	return runUninstallAction(items, UninstallUnregister, out, func(item UninstallItem) (string, string, error) {
		if err := item.service.Unregister(ctx); err != nil {
			return "", config.Text("install.uninstall_unregister_failed", item.service.Kind, item.Path, err), err
		}
		return config.Text("install.uninstall_unregistered", item.service.Kind, item.Path), "", nil
	})
}

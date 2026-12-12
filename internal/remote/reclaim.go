package remote

import (
	"context"
	"encoding/json"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcadmission"
)

// The reclaim of one card removes its task worktrees as soon as its executor
// stopped, without the retention period of `kander gc`. Every protection of the
// client gc applies unchanged: it runs the same judgement and removal code.

// TaskWorktreeTimeout bounds one reclaim by a command that ran past the time
// budget of its own work.
const TaskWorktreeTimeout = 60 * time.Second

// WorktreeWait says why a kept worktree waits for its executor.
type WorktreeWait string

const (
	// WorktreeWaitInside is a command that runs inside the worktree.
	WorktreeWaitInside WorktreeWait = "inside"
	// WorktreeWaitExecutor is an executor that is not seen stopped.
	WorktreeWaitExecutor WorktreeWait = "executor"
	// WorktreeWaitUnconfirmed is an executor whose stop cannot be confirmed.
	WorktreeWaitUnconfirmed WorktreeWait = "unconfirmed"
)

// ReclaimedWorktree is one worktree a pass removed: <task>/g<n> and its path.
type ReclaimedWorktree struct {
	ID   string
	Path string
}

// TaskWorktreeOptions selects the reclaim of one card.
type TaskWorktreeOptions struct {
	// Checkout is the working directory of the command when it is a checkout
	// of the repository of the card's worktrees (TaskCheckout), or empty.
	Checkout string
	// Probe classifies the retained executors; nil uses the registered probe.
	Probe ExecutorProbe
	// Mainline is the integration target of a card without INTEGRATION_TARGET.
	Mainline string
}

// TaskWorktreeReport is the outcome of one reclaim. A kept entry names either
// <task>/g<n> or a task branch; Errors are failures that stopped the pass or
// an entry.
type TaskWorktreeReport struct {
	Removed []ReclaimedWorktree
	Kept    []GCEntry
	Errors  []string
}

var executorProbe ExecutorProbe

// RegisterExecutorProbe provides the executor observation, which this package
// cannot import; liveness registers it when the program starts.
func RegisterExecutorProbe(probe ExecutorProbe) { executorProbe = probe }

// RegisteredExecutorProbe is the registered observation, nil when none is: every
// recorded executor is then unknown, which keeps its worktree.
func RegisteredExecutorProbe() ExecutorProbe { return executorProbe }

// ReclaimTaskWorktrees removes the task worktree and the local task branch of
// every generation of a terminal card that this client home recorded, then
// finishes interrupted removals. It touches nothing else of the client gc: no
// review runtime, journal, evidence or tracking ref, and no server gc. A card
// that is not terminal or has no record is left alone.
func (s *Session) ReclaimTaskWorktrees(ctx context.Context, task string, opts TaskWorktreeOptions) TaskWorktreeReport {
	var report TaskWorktreeReport
	fail := func(err error) TaskWorktreeReport {
		report.Errors = append(report.Errors, err.Error())
		return report
	}
	if !api.ValidIdentity(task) {
		return fail(errors.New(config.Text("remote.worktree_reclaim_task_invalid", task)))
	}
	root := filepath.Join(s.Home, "projects", projectNamespace(s.ServerURL, s.Info.ID))
	recorded, err := s.hasWorktreeRecords(root, task)
	if err != nil {
		return fail(err)
	}
	if !recorded {
		return report
	}
	card, err := s.Project.Show(ctx, task)
	if err != nil {
		return fail(err)
	}
	if !gcTerminalState(card.State) {
		return report
	}
	probe := opts.Probe
	if probe == nil {
		probe = RegisteredExecutorProbe()
	}
	project := &GCProject{Name: s.Info.Name, ID: s.Info.ID}
	summary := api.TaskSummary{TaskID: task, State: card.State}
	r := &gcRun{s: s, opts: GCOptions{Now: time.Now(), Probe: probe, Mainline: opts.Mainline, Checkout: opts.Checkout},
		root: root, tasks: map[string]api.TaskSummary{task: summary}, report: project, immediate: true, localKnown: true, unsure: map[string]bool{}}
	if err := r.checkIdentity(); err != nil {
		return fail(err)
	}
	repos := map[string]*gcRepository{}
	r.resumeTaskRemovals(ctx, task, repos)
	r.collectTaskWorktrees(ctx, summary, repos, map[string][]string{})
	r.removeEmptyDirectory(filepath.Join(root, "worktrees", task))
	r.pruneRepositories(ctx, repos)
	report.Removed = r.removed
	report.Kept = append(project.Worktrees.Kept, project.Branches.Kept...)
	report.Errors = append(report.Errors, project.Errors...)
	return report
}

// worktreeRecordDirs are the record directories of one card below the client
// project directory.
func worktreeRecordDirs(root, task string) []string {
	return []string{filepath.Join(root, "worktree-intents", task), filepath.Join(root, "gc-removals", task)}
}

func (s *Session) hasWorktreeRecords(root, task string) (bool, error) {
	for _, dir := range worktreeRecordDirs(root, task) {
		exists, err := fs.DirectoryExists(s.Home, dir)
		if err != nil || exists {
			return exists, err
		}
	}
	return false, nil
}

// WorktreeTasks lists the cards with a worktree intent or removal record in this
// client home, sorted.
func (s *Session) WorktreeTasks() ([]string, error) {
	root := filepath.Join(s.Home, "projects", projectNamespace(s.ServerURL, s.Info.ID))
	var tasks []string
	for _, name := range []string{"worktree-intents", "gc-removals"} {
		entries, err := fs.ListDirectory(s.Home, filepath.Join(root, name))
		if errors.Is(err, os.ErrNotExist) {
			continue
		}
		if err != nil {
			return nil, err
		}
		for _, entry := range entries {
			if entry.Kind == fs.KindDirectory && api.ValidIdentity(entry.Name) {
				tasks = append(tasks, entry.Name)
			}
		}
	}
	slices.Sort(tasks)
	return slices.Compact(tasks), nil
}

// TaskCheckout returns dir when it is a checkout of the repository that holds
// one of the card's recorded worktrees, and false otherwise: a command run
// elsewhere cannot be inside one of them.
func (s *Session) TaskCheckout(ctx context.Context, task, dir string) (string, bool) {
	if dir == "" || !api.ValidIdentity(task) {
		return "", false
	}
	root := filepath.Join(s.Home, "projects", projectNamespace(s.ServerURL, s.Info.ID))
	own, err := gitCommand(ctx, dir, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", false
	}
	for _, candidate := range s.recordedRepositories(root, task) {
		common, err := gitCommand(ctx, candidate, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err == nil && filepath.Clean(common) == filepath.Clean(own) {
			return dir, true
		}
	}
	return "", false
}

// recordedRepositories lists the directories the card's records name a
// repository with: each worktree, its project main worktree, and the main
// repository of a removal record. Unreadable records name nothing; the reclaim
// reports them.
func (s *Session) recordedRepositories(root, task string) []string {
	var out []string
	for _, dir := range worktreeRecordDirs(root, task) {
		entries, err := fs.ListDirectory(s.Home, dir)
		if err != nil {
			continue
		}
		for _, entry := range entries {
			if entry.Kind != fs.KindFile || !strings.HasSuffix(entry.Name, ".json") {
				continue
			}
			data, err := fs.ReadRegularFile(s.Home, filepath.Join(dir, entry.Name))
			if err != nil {
				continue
			}
			var record struct {
				Path       string `json:"path"`
				Repository string `json:"repository"`
			}
			if json.Unmarshal(data, &record) != nil || record.Path == "" {
				continue
			}
			if record.Repository != "" {
				out = append(out, record.Repository)
			}
			out = append(out, record.Path)
			if main := filepath.Dir(filepath.Dir(filepath.Dir(record.Path))); filepath.Base(filepath.Dir(filepath.Dir(record.Path))) == worktreesDir {
				out = append(out, main)
			}
		}
	}
	return out
}

// ForgetReleasedCredential removes this host's credential of a card whose claim
// the server reports released, the removal the worker makes at its next renewal.
// A command that ends a card then does not keep its own worktree because the
// worker has not caught up yet.
func (s *Session) ForgetReleasedCredential(card api.Task) error {
	claim := card.Claim
	if claim == nil {
		return nil
	}
	released, ok := gcBegin(clientgcadmission.ReleasedClaim{Released: claim.Status == api.ClaimReleased, Own: claim.ClientID == s.Client.ClientID()})
	if !ok {
		return nil
	}
	credential, found, err := s.credentialFor(card.TaskID, claim.ExecutionID)
	if err != nil || !gcAllows(released, clientgcadmission.ForgetCredential{
		Found: found, Generation: credential.Generation == claim.Generation, Task: credential.ResourceKind == "",
	}) {
		return err
	}
	return RemoveCredential(s.Home, credential)
}

// OpenRegistered opens the project of a host registration without changing
// anything, as `kander gc` opens the bound one: the existing client identity, no
// server or credential worker started, no question and no registration. The
// configuration is the one of the registered directory, which must still bind
// the registered server and project.
func OpenRegistered(ctx context.Context, home string, reg ProjectRegistration) (*Session, *config.Config, error) {
	if info, err := os.Stat(reg.Root); err != nil || !info.IsDir() {
		return nil, nil, errors.New(config.Text("host.check_missing_dir", reg.Root))
	}
	cfg, err := config.LoadFor(reg.Root)
	if err != nil {
		return nil, nil, errors.New(config.Text("host.check_config", reg.Root, err.Error()))
	}
	if config.ServerURL(cfg) != reg.ServerURL || cfg.Project.Name != reg.Project {
		return nil, nil, errors.New(config.Text("host.check_binding", reg.Root, reg.Project, reg.ServerURL))
	}
	id, err := existingClientID(home)
	if err != nil {
		return nil, nil, err
	}
	if id == "" {
		return nil, nil, errors.New(config.Text("remote.worktree_reclaim_no_identity", home))
	}
	c, err := client.New(reg.ServerURL, id)
	if err != nil {
		return nil, nil, err
	}
	if _, err := c.CheckCompatible(ctx); err != nil {
		return nil, nil, err
	}
	info, err := c.ProjectByName(ctx, reg.Project)
	if err != nil {
		return nil, nil, err
	}
	return &Session{ServerURL: reg.ServerURL, Client: c, Project: c.Project(info.ID), Info: info, Home: home}, cfg, nil
}

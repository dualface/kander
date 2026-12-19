package remote

import (
	"context"
	"errors"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"time"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/client"
	"github.com/dualface/kander/v2/internal/command"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcadmission"
)

const TaskWorktreeTimeout = 60 * time.Second

type WorktreeWait string

const (
	WorktreeWaitInside WorktreeWait = "inside"

	WorktreeWaitExecutor WorktreeWait = "executor"

	WorktreeWaitUnconfirmed WorktreeWait = "unconfirmed"
)

type ReclaimedWorktree struct {
	ID   string
	Path string
}

type TaskWorktreeOptions struct {
	Checkout string

	Probe ExecutorProbe

	Mainline string
}

type TaskWorktreeReport struct {
	Removed []ReclaimedWorktree
	Kept    []GCEntry
	Errors  []string
}

var executorProbe ExecutorProbe

func RegisterExecutorProbe(probe ExecutorProbe) { executorProbe = probe }

func RegisteredExecutorProbe() ExecutorProbe { return executorProbe }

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
	if card.SharedWorktreeID != "" || !gcTerminalState(card.State) {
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

func (s *Session) recordedRepositories(root, task string) []string {
	var out []string
	type pathRecord struct {
		Path       string `json:"path"`
		Repository string `json:"repository"`
	}
	for _, dir := range worktreeRecordDirs(root, task) {
		_ = walkJSONEntries(s.Home, dir, true, func(_, path string) error {
			record, err := readJSON[pathRecord](s.Home, path)
			if err != nil || record.Path == "" {
				return nil
			}
			if record.Repository != "" {
				out = append(out, record.Repository)
			}
			out = append(out, record.Path)
			if main := filepath.Dir(filepath.Dir(filepath.Dir(record.Path))); filepath.Base(filepath.Dir(filepath.Dir(record.Path))) == worktreesDir {
				out = append(out, main)
			}
			return nil
		})
	}
	return out
}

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

var reclaimTaskWorktrees = (*Session).ReclaimTaskWorktrees

var cleanTaskEvidence = (*Session).CleanTaskEvidence

func reclaimsAfterMove(state, dispatchID string, replayed bool) bool {
	return state == "done" && dispatchID == "" && !replayed
}

func reclaimAfterDone(ctx context.Context, s *Session, cfg *config.Config, task api.Task) {
	ctx, cancel := context.WithTimeout(context.WithoutCancel(ctx), TaskWorktreeTimeout)
	defer cancel()
	cwd, err := os.Getwd()
	if err != nil {
		return
	}
	checkout, ok := s.TaskCheckout(ctx, task.TaskID, cwd)
	if !ok {
		return
	}
	failed := func(text string) {
		remark("worktree_reclaim_failed", config.Text("remote.worktree_reclaim_failed", task.TaskID, command.Escape(text)))
	}
	if err := s.ForgetReleasedCredential(task); err != nil {
		failed(err.Error())
	}
	report := reclaimTaskWorktrees(s, ctx, task.TaskID, TaskWorktreeOptions{Checkout: checkout, Mainline: config.MainlineBranch(cfg)})
	var waiting []string
	for _, kept := range report.Kept {
		if kept.Wait != "" {
			waiting = append(waiting, kept.ID)
			continue
		}
		remark("worktree_kept", config.Text("remote.worktree_kept", kept.ID, command.Escape(kept.Reason)))
	}
	if len(waiting) > 0 {
		remark("worktree_reclaim_pending", config.Text("remote.worktree_reclaim_pending", strings.Join(waiting, ", ")))
	}
	for _, failure := range report.Errors {
		failed(failure)
	}
}

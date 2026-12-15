package remote

import (
	"context"
	"errors"
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"

	"github.com/dualface/kander/v2/api"
	"github.com/dualface/kander/v2/internal/board"
	"github.com/dualface/kander/v2/internal/config"
	"github.com/dualface/kander/v2/internal/fs"
	"github.com/dualface/kander/v2/internal/statemachine/clientgcadmission"
)

type gcRepository struct {
	targets map[string]gcTarget
	pruned  bool

	origin  error
	checked bool

	lazyRisk    bool
	lazyChecked bool
}

type gcTarget struct {
	commit  string
	present bool
	err     error
}

type gcWorktree struct {
	id     string
	task   string
	intent ExecutionWorktree

	anchor string

	main string

	intentPath string

	tip string
}

func (r *gcRun) collectWorktrees(ctx context.Context) {
	r.localKnown = true
	repos := map[string]*gcRepository{}
	evidence := map[string][]string{}
	r.resumeRemovals(ctx, repos)
	intents := filepath.Join(r.root, "worktree-intents")
	tasks, complete := r.listTaskDirectories(intents, true)
	r.localKnown = r.localKnown && complete
	for _, task := range tasks {
		summary, ok := r.terminalTask(task)
		if !ok {
			continue
		}
		r.collectTaskWorktrees(ctx, summary, repos, evidence)
	}
	worktrees := filepath.Join(r.root, "worktrees")
	tasks, _ = r.listTaskDirectories(worktrees, false)
	for _, task := range tasks {
		if _, ok := r.terminalTask(task); ok {
			r.removeEmptyDirectory(filepath.Join(worktrees, task))
		}
	}
	r.pruneRepositories(ctx, repos)
}

func (r *gcRun) collectTaskWorktrees(ctx context.Context, summary api.TaskSummary, repos map[string]*gcRepository, evidence map[string][]string) {
	task := summary.TaskID
	dir := filepath.Join(r.root, "worktree-intents", task)
	entries, err := fs.ListDirectory(r.s.Home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return
	}
	if err != nil {
		r.fail(err)
		r.unsure[task] = true
		return
	}
	emptyDirs := map[string]string{}
	for _, entry := range entries {
		generation, ok := intentGeneration(entry)
		if !ok {
			if strings.HasPrefix(entry.Name, "g") && strings.HasSuffix(entry.Name, ".json") {
				r.unsure[task] = true
			}
			continue
		}
		r.collectWorktree(ctx, summary, generation, filepath.Join(dir, entry.Name), repos, evidence, emptyDirs)
	}
	for emptied, main := range emptyDirs {
		r.removeEmptyTaskDirectory(main, emptied)
	}
	r.removeEmptyDirectory(dir)
}

func (r *gcRun) pruneRepositories(ctx context.Context, repos map[string]*gcRepository) {
	for _, dir := range slices.Sorted(maps.Keys(repos)) {
		if repos[dir].pruned {
			if _, err := r.git(ctx, dir, "worktree", "prune"); err != nil {
				r.fail(err)
			}
		}
	}
}

func (r *gcRun) listTaskDirectories(dir string, records bool) ([]string, bool) {
	entries, err := fs.ListDirectory(r.s.Home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, true
	}
	if err != nil {
		r.fail(err)
		return nil, false
	}
	var tasks []string
	for _, entry := range entries {
		if entry.Kind == fs.KindDirectory && api.ValidIdentity(entry.Name) {
			tasks = append(tasks, entry.Name)
		} else if records && api.ValidIdentity(entry.Name) {
			r.unsure[entry.Name] = true
		}
	}
	slices.Sort(tasks)
	return tasks, true
}

func (r *gcRun) removeEmptyDirectory(dir string) {
	r.removeEmptyDirectoryAt(r.s.Home, dir)
}

func (r *gcRun) removeEmptyDirectoryAt(anchor, dir string) {
	entries, err := fs.ListDirectory(anchor, dir)
	if errors.Is(err, os.ErrNotExist) || err == nil && len(entries) > 0 {
		return
	}
	if err == nil && r.opts.DryRun {
		r.work = true
		return
	}
	if err == nil {
		_, err = fs.RemoveEmptyDirectoryIfExists(anchor, dir)
	}
	if err != nil {
		r.fail(err)
	}
}

func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

func physicallyWithin(path, dir string) (bool, error) {
	if within(path, dir) {
		return true, nil
	}
	realPath, err := filepath.EvalSymlinks(path)
	if err != nil {
		return false, err
	}
	realDir, err := filepath.EvalSymlinks(dir)
	if err != nil {
		return false, err
	}
	return within(realPath, realDir), nil
}

func intentGeneration(entry fs.DirEntry) (uint64, bool) {
	digits, ok := strings.CutSuffix(strings.TrimPrefix(entry.Name, "g"), ".json")
	if entry.Kind != fs.KindFile || !ok || !strings.HasPrefix(entry.Name, "g") || digits == "" || strings.Trim(digits, "0123456789") != "" {
		return 0, false
	}
	generation, err := strconv.ParseUint(digits, 10, 64)
	return generation, err == nil && generation > 0
}

func (r *gcRun) collectWorktree(ctx context.Context, summary api.TaskSummary, generation uint64, intentPath string, repos map[string]*gcRepository, evidence map[string][]string, emptyDirs map[string]string) {
	absent := false
	defer func() {
		if !absent {
			r.unsure[summary.TaskID] = true
		}
	}()
	w := gcWorktree{id: fmt.Sprintf("%s/g%d", summary.TaskID, generation), task: summary.TaskID, intentPath: intentPath}
	if r.blockedRemovals[w.id] {
		return
	}
	var err error
	w.intent, err = readJSON[ExecutionWorktree](r.s.Home, intentPath)
	located := false
	if err == nil {
		w.anchor, w.main, located = r.worktreeLocation(w.task, generation, w.intent.Path)
	}
	expected := filepath.Clean(w.intent.Path)
	if err != nil || w.intent.Generation != generation || !located || !api.ValidIdentity(w.intent.ExecutionID) {
		r.report.Worktrees.keep(w.id, config.Text("gc.client_intent_damaged", intentPath))
		return
	}
	exists, err := fs.DirectoryExists(w.anchor, expected)
	if err != nil {
		r.report.Worktrees.keep(w.id, err.Error())
		return
	}
	if !exists {
		absent = true
		if w.main != "" {
			emptyDirs[filepath.Dir(expected)] = w.main
		}
		return
	}
	if !r.immediate {
		finished, ok := cardTime(summary.CompletedAt)
		if !ok {
			info, err := os.Lstat(expected)
			if err != nil {
				r.report.Worktrees.keep(w.id, err.Error())
				return
			}
			finished = info.ModTime()
		}
		if !finished.Before(r.cutoff) {
			return
		}
	}
	if r.opts.Checkout != "" {
		inside, err := physicallyWithin(r.opts.Checkout, expected)
		if err != nil {
			r.report.Worktrees.keep(w.id, config.Text("gc.client_inside_unknown", err.Error()))
			return
		}
		if inside {
			r.report.Worktrees.keepWaiting(w.id, config.Text("gc.client_inside"), WorktreeWaitInside)
			return
		}
	}
	if !api.KnownExecutionBranch(w.intent.Branch, r.s.Info.ID, w.task, generation) {
		r.report.Worktrees.keep(w.id, config.Text("gc.client_branch_name", w.intent.Branch))
		return
	}
	lockPath := filepath.Join(credentialDir(r.s.Home, r.s.ServerURL, r.s.Info.ID, w.task), "worktree-"+w.intent.ExecutionID+".lock")
	release, held, err := r.tryLock(lockPath)
	if err != nil {
		r.report.Worktrees.keep(w.id, err.Error())
		return
	}
	if !held {
		r.report.Worktrees.keep(w.id, config.Text("gc.client_locked", lockPath))
		return
	}
	defer func() {
		if err := release(); err != nil {
			r.fail(err)
		}
	}()
	reason, wait, deferred, repo := r.judgeWorktree(ctx, &w, repos, evidence)
	switch {
	case deferred:
		r.report.Worktrees.Deferred = append(r.report.Worktrees.Deferred, GCEntry{ID: w.id, Reason: reason})
		return
	case reason != "":
		r.report.Worktrees.keepWaiting(w.id, reason, wait)
		return
	}
	var size int64
	if !r.immediate {

		size = treeSize(expected)
	}
	if r.removeWorktree(ctx, w, repo, repos) {
		r.report.Worktrees.add(size)
		if r.opts.DryRun {
			r.report.Branches.add(0)
		} else {
			r.removed = append(r.removed, ReclaimedWorktree{ID: w.id, Path: w.intent.Path})
		}
		absent = true
	}
}

func (r *gcRun) judgeWorktree(ctx context.Context, w *gcWorktree, repos map[string]*gcRepository, evidence map[string][]string) (reason string, wait WorktreeWait, deferred bool, repo string) {
	card, err := r.s.Project.Show(ctx, w.task)
	if err != nil {
		r.fail(err)
		return err.Error(), "", false, ""
	}
	start := clientgcadmission.BeginWorktree{Terminal: gcTerminalState(card.State)}
	if c := card.Claim; c != nil {
		start.Standing = api.ClaimStands(c.Status)
		start.SameClient = c.ClientID == r.s.Client.ClientID()
		start.SameGeneration = c.Generation == w.intent.Generation
	}
	checking, ok := gcBegin(start)
	if !ok {
		if !start.Terminal {
			return config.Text("gc.client_card_changed", card.State), "", false, ""
		}
		return config.Text("gc.client_claim_valid"), "", false, ""
	}
	idle, reason, wait := r.localExecution(ctx, *w, checking)
	if reason != "" {
		return reason, wait, false, ""
	}
	repo, reason = r.worktreeRepository(ctx, *w)
	if reason != "" {
		return reason, "", false, ""
	}
	if w.main != "" && filepath.Clean(repo) != w.main {
		return config.Text("gc.client_intent_damaged", w.intentPath), "", false, ""
	}
	if _, found := repos[repo]; !found {
		repos[repo] = &gcRepository{targets: map[string]gcTarget{}}
	}
	if r.repository == "" {
		r.repository = repo
	}
	if r.lazyFetchRisk(ctx, repo, repos[repo]) {
		return config.Text("gc.client_lazy_fetch_deferred"), "", true, repo
	}
	status, err := r.git(ctx, w.intent.Path, "--no-optional-locks", "status", "--porcelain", "--untracked-files=all")
	if err != nil {
		return err.Error(), "", false, repo
	}
	if status != "" {
		return config.Text("gc.client_dirty"), "", false, repo
	}
	tip, err := r.git(ctx, w.intent.Path, "rev-parse", "--verify", "HEAD^{commit}")
	if err != nil {
		return err.Error(), "", false, repo
	}
	w.tip = tip
	facts := clientgcadmission.JudgeTip{Clean: status == "", Base: tip == w.intent.Base}
	if gcAllows(idle, facts) {
		return "", "", false, repo
	}

	if cache := repos[repo]; !cache.checked {
		cache.checked = true
		if r.s.Info.Remote == "" {
			cache.origin = errors.New(config.Text("remote.git_remote_mismatch"))
		} else {
			cache.origin = r.s.newTransport(r.git).Verify(ctx, repo)
		}
	}
	if err := repos[repo].origin; err != nil {
		return r.bindingText("gc.client_origin_unverified", repo, err.Error()), "", false, repo
	}
	target, err := board.IntegrationTargetOf(card.Text)
	if err != nil {
		return err.Error(), "", false, repo
	}
	if target == "" {
		target = r.opts.Mainline
	}
	resolved := r.integrationTarget(ctx, repo, target, repos[repo])
	switch {
	case resolved.err != nil:
		return resolved.err.Error(), "", false, repo
	case resolved.commit != "" && !resolved.present:
		return r.bindingText("gc.client_fetch_deferred", target), "", true, repo
	case resolved.commit != "":
		contained, err := r.ancestor(ctx, repo, tip, resolved.commit)
		if err != nil && r.opts.DryRun {

			return r.bindingText("gc.client_fetch_deferred", target), "", true, repo
		}
		if err != nil {
			return err.Error(), "", false, repo
		}
		facts.Integrated = contained
		if gcAllows(idle, facts) {
			return "", "", false, repo
		}
	}
	facts.Delivered = card.Delivery != nil && card.Delivery.Commit == tip
	if facts.Delivered {
		refs, err := r.taskEvidence(ctx, repo, w.task, evidence)
		if err != nil {
			return err.Error(), "", false, repo
		}
		facts.Evidence = slices.Contains(refs, tip)
		if gcAllows(idle, facts) {
			return "", "", false, repo
		}
	}
	return r.bindingText("gc.client_unintegrated", tip, target), "", false, repo
}

func (r *gcRun) localExecution(ctx context.Context, w gcWorktree, checking clientgcadmission.State) (clientgcadmission.State, string, WorktreeWait) {
	credential := filepath.Join(credentialDir(r.s.Home, r.s.ServerURL, r.s.Info.ID, w.task), w.intent.ExecutionID+".json")
	data, held, err := readSharedFileIfExists(r.s.Home, credential)
	if err != nil {
		return checking, err.Error(), ""
	}
	var current RetainedExecution
	if held {
		var reason string
		current, reason = r.stoppedExecution(w, credential, data)
		if reason != "" {
			return checking, reason, ""
		}
	}
	launch, record, err := r.assessLaunch(ctx, w.task, w.intent.ExecutionID, held)
	if err != nil {
		if held {
			return checking, config.Text("gc.client_credential_receipt", credential, record, err.Error()), ""
		}
		return checking, config.Text("gc.client_launch_unconfirmed", record, err.Error()), ""
	}
	facts := clientgcadmission.LocalClear{HasCredential: held, Stopped: current.ExecutionID != "", Unfinished: launch.unfinished}
	var reason string
	var wait WorktreeWait
	if !launch.unfinished {
		executions, err := r.retainedExecutions(w, launch)
		if err != nil {
			return checking, err.Error(), ""
		}
		if held {

			executions = slices.DeleteFunc(executions, func(e RetainedExecution) bool { return e.ExecutionID == current.ExecutionID })
			executions = append(executions, current)
		}
		reason, wait = r.executorWait(ctx, w.task, executions)
		facts.AllStopped = reason == ""
	}
	idle, ok := clientgcadmission.Step(checking, facts, clientgcadmission.Params{})
	if ok {
		return idle, "", ""
	}
	if reason != "" {
		return checking, reason, wait
	}
	if held {
		return checking, config.Text("gc.client_credential", credential), ""
	}
	return checking, config.Text("gc.client_launch_pending", w.intent.ExecutionID), ""
}

func (r *gcRun) executorWait(ctx context.Context, task string, executions []RetainedExecution) (string, WorktreeWait) {
	if len(executions) == 0 {
		return "", ""
	}
	var statuses []string
	if r.opts.Probe != nil {
		statuses = r.opts.Probe(ctx, executions)
	}
	for i, execution := range executions {
		observed := i < len(statuses) && statuses[i] != ""
		status := "unknown"
		if observed {
			status = statuses[i]
		}
		if status == "stopped" {
			continue
		}
		wait := WorktreeWaitExecutor
		if gcCheck(clientgcadmission.WaitUnconfirmed{Observed: observed, Unknown: status == "unknown"}) {
			wait = WorktreeWaitUnconfirmed
		}
		return config.Text("gc.client_executor", execution.Window+" "+status, task), wait
	}
	return "", ""
}

func (r *gcRun) retainedExecutions(w gcWorktree, launch gcLaunch) ([]RetainedExecution, error) {
	dir := filepath.Join(r.s.Home, "retained-executions", projectNamespace(r.s.ServerURL, r.s.Info.ID), w.task)
	var out []RetainedExecution
	err := walkJSONEntries(r.s.Home, dir, true, func(name, path string) error {
		value, err := readJSON[RetainedExecution](r.s.Home, path)
		if err != nil {
			if isJSONDecodeError(err) {
				return fmt.Errorf("%s: %w", path, err)
			}
			return err
		}
		if value.Generation != w.intent.Generation && filepath.Clean(value.Worktree) != filepath.Clean(w.intent.Path) {
			return nil
		}
		if (value.Window != "" || value.Session != "") && !r.skipProbe(w, launch, name, value) {
			out = append(out, value)
		}
		return nil
	})
	return out, err
}

func (r *gcRun) worktreeRepository(ctx context.Context, w gcWorktree) (repo, reason string) {
	common, err := r.git(ctx, w.intent.Path, "rev-parse", "--path-format=absolute", "--git-common-dir")
	if err != nil {
		return "", config.Text("gc.client_not_worktree", w.intent.Path)
	}
	if r.opts.Checkout != "" {
		own, err := r.git(ctx, r.opts.Checkout, "rev-parse", "--path-format=absolute", "--git-common-dir")
		if err != nil {
			return "", err.Error()
		}
		if filepath.Clean(own) != filepath.Clean(common) {
			return "", config.Text("gc.client_repository_mismatch", common, own)
		}
	}
	listing, err := r.git(ctx, w.intent.Path, "worktree", "list", "--porcelain", "-z")
	if err != nil {
		return "", err.Error()
	}
	registered := false
	for line := range strings.SplitSeq(listing, "\x00") {
		path, ok := strings.CutPrefix(line, "worktree ")
		if !ok {
			continue
		}
		if repo == "" {
			repo = path
		}
		if filepath.Clean(path) == filepath.Clean(w.intent.Path) {
			registered = true
		}
	}
	if repo == "" || !registered || filepath.Clean(repo) == filepath.Clean(w.intent.Path) {
		return "", config.Text("gc.client_not_worktree", w.intent.Path)
	}
	head, err := r.git(ctx, w.intent.Path, "symbolic-ref", "-q", "HEAD")
	if err != nil || head != "refs/heads/"+w.intent.Branch {
		return "", config.Text("gc.client_head_mismatch", head, w.intent.Branch)
	}
	return repo, ""
}

func (r *gcRun) integrationTarget(ctx context.Context, repo, target string, cache *gcRepository) gcTarget {
	if cached, found := cache.targets[target]; found {
		return cached
	}
	var resolved gcTarget
	if r.opts.DryRun || api.IsLocalRemote(r.s.Info.Remote) {
		listed, err := r.s.newTransport(r.git).ListRefs(ctx, repo, "refs/heads/"+target)
		if err != nil {
			resolved.err = err
		} else if fields := strings.Fields(listed); len(fields) >= 2 && fields[1] == "refs/heads/"+target && api.CommitSHA(fields[0]) {
			resolved.commit = fields[0]
			_, err := r.git(ctx, repo, "cat-file", "-e", resolved.commit+"^{commit}")
			resolved.present = err == nil
		}
	} else {
		if commit, err := r.s.newTransport(r.git).FetchTarget(ctx, repo, target); err != nil {
			resolved.err = err
		} else {
			resolved.commit, resolved.present = commit, true
		}
	}
	cache.targets[target] = resolved
	return resolved
}

func (r *gcRun) taskEvidence(ctx context.Context, repo, task string, cache map[string][]string) ([]string, error) {
	if refs, found := cache[task]; found {
		return refs, nil
	}
	listed, err := r.s.newTransport(r.git).ListRefs(ctx, repo, taskEvidencePrefix(r.s.Info.ID, task)+"*")
	if err != nil {
		return nil, err
	}
	var commits []string
	for line := range strings.Lines(listed) {
		if fields := strings.Fields(line); len(fields) >= 2 && api.CommitSHA(fields[0]) {
			commits = append(commits, fields[0])
		}
	}
	cache[task] = commits
	return commits, nil
}

func (r *gcRun) worktreeLocation(task string, generation uint64, path string) (anchor, main string, ok bool) {
	if filepath.Clean(path) == legacyWorktreePath(r.root, task, generation) {
		return r.s.Home, "", true
	}
	main, ok = projectWorktreeMain(path, task, generation)
	return main, main, ok
}

func (r *gcRun) removeEmptyTaskDirectory(main, dir string) {
	if r.opts.Checkout != "" {
		inside, err := physicallyWithin(r.opts.Checkout, dir)
		if errors.Is(err, os.ErrNotExist) {
			return
		}
		if err != nil {
			r.fail(err)
			return
		}
		if inside {
			return
		}
	}
	r.removeEmptyDirectoryAt(main, dir)
}

func (r *gcRun) bindingText(id string, args ...any) string {
	if api.IsLocalRemote(r.s.Info.Remote) {
		id = strings.Replace(id, "gc.client_", "gc.client_local_", 1)
	}
	return config.Text(id, args...)
}

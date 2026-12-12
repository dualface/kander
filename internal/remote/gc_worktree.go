package remote

import (
	"context"
	"encoding/json"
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

// gcRepository caches what the worktree category learns about one main
// repository during a pass: the remote integration targets it resolved and
// whether a worktree was removed from it since its last prune (so the pass
// ends with one prune).
type gcRepository struct {
	targets map[string]gcTarget
	pruned  bool
	// origin is why the repository's origin is not the project's common
	// remote, or nil once it was verified; checked says it was looked at.
	origin  error
	checked bool
	// lazyRisk says a dry run's probes could fetch objects lazily here;
	// lazyChecked says it was looked at.
	lazyRisk    bool
	lazyChecked bool
}

// gcTarget is the remote integration target of one repository: the commit
// refs/remotes/origin/<target> names after a fetch (or what ls-remote lists
// in a dry run), and whether that commit is present locally.
type gcTarget struct {
	commit  string
	present bool
	err     error
}

// gcWorktree is one generation's worktree candidate while it is judged.
type gcWorktree struct {
	id     string
	task   string
	intent ExecutionWorktree
	// anchor is the directory the no-follow checks of the worktree path start
	// from: the client home for the client-private location of earlier
	// releases, the project main worktree otherwise.
	anchor string
	// main is the project main worktree the path names, empty for the
	// client-private location; Git must report the same main worktree.
	main string
	// intentPath is the intent record the worktree was read from.
	intentPath string
	// tip is the commit judgeWorktree read; only a branch still at it is removed.
	tip string
}

// collectWorktrees removes the worktree and the task branch of each generation
// of a terminal card that passes every condition of the client gc contract,
// then its intent record, the emptied task directories, and prunes Git's
// worktree registry once per repository.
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

// collectTaskWorktrees judges every generation with an intent record of one
// terminal card, then drops the emptied task directories.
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

// pruneRepositories ends a pass with one prune of Git's worktree registry in
// every repository a worktree was removed from.
func (r *gcRun) pruneRepositories(ctx context.Context, repos map[string]*gcRepository) {
	for _, dir := range slices.Sorted(maps.Keys(repos)) {
		if repos[dir].pruned {
			if _, err := r.git(ctx, dir, "worktree", "prune"); err != nil {
				r.fail(err)
			}
		}
	}
}

// listTaskDirectories lists the task directories below dir, sorted; a missing
// dir has none. For record directories, a non-directory task entry prevents
// confirmation that the card has no retained worktree.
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

// removeEmptyDirectory removes dir below the client home when it holds
// nothing. A dry run only notes that there is such a directory to remove.
func (r *gcRun) removeEmptyDirectory(dir string) {
	r.removeEmptyDirectoryAt(r.s.Home, dir)
}

// removeEmptyDirectoryAt is removeEmptyDirectory for a directory below anchor,
// which no-follow checks start from.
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

// within reports whether path is dir or below it.
func within(path, dir string) bool {
	rel, err := filepath.Rel(dir, path)
	return err == nil && rel != ".." && !strings.HasPrefix(rel, ".."+string(filepath.Separator))
}

// physicallyWithin reports whether path is dir or below it, as written or
// after resolving symbolic links on both sides: a working directory entered
// through a link has a logical path that names another directory.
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

// intentGeneration reads the generation of a g<n>.json intent record name.
func intentGeneration(entry fs.DirEntry) (uint64, bool) {
	digits, ok := strings.CutSuffix(strings.TrimPrefix(entry.Name, "g"), ".json")
	if entry.Kind != fs.KindFile || !ok || !strings.HasPrefix(entry.Name, "g") || digits == "" || strings.Trim(digits, "0123456789") != "" {
		return 0, false
	}
	generation, err := strconv.ParseUint(digits, 10, 64)
	return generation, err == nil && generation > 0
}

// collectWorktree judges one generation of a terminal card. A missing worktree
// can leave an empty task directory to collect without retention. An existing
// worktree must be older than retention and satisfy every protection below.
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
	data, err := fs.ReadRegularFile(r.s.Home, intentPath)
	if err == nil {
		err = json.Unmarshal(data, &w.intent)
	}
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
		// Only the gc reports freed bytes; the walk cannot be canceled.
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

// judgeWorktree checks the conditions that need the held lock: the card read
// again, the claim and credential of this host, the executors, the Git state
// of the worktree and its branch tip. It returns the reason to keep the
// worktree (empty when it may go), whether it waits for the executor, whether
// a dry run defers it to the fetch of a real run, and the main repository it
// belongs to. It records the judged tip in w.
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
	// Integration and delivery evidence count only from the project's own
	// common remote: a clone whose origin points elsewhere proves nothing.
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
			// Without lazy fetch a partial clone may miss an object the
			// ancestry needs; the run fetches the target first.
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

// localExecution produces an idle judgement only after checking both the
// current credential and the retained executors. Launch actions can outlive
// the credential file, so every generation needs the receipt check.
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
			// The credential is the newest record of its execution.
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

// retainedExecutions lists the retained executions of this generation that
// record an executor. One that records neither a window nor a session had no
// executor Kander started, so there is nothing to probe.
func (r *gcRun) retainedExecutions(w gcWorktree, launch gcLaunch) ([]RetainedExecution, error) {
	dir := filepath.Join(r.s.Home, "retained-executions", projectNamespace(r.s.ServerURL, r.s.Info.ID), w.task)
	entries, err := fs.ListDirectory(r.s.Home, dir)
	if errors.Is(err, os.ErrNotExist) {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	var out []RetainedExecution
	for _, entry := range entries {
		if entry.Kind != fs.KindFile || !strings.HasSuffix(entry.Name, ".json") {
			continue
		}
		data, err := fs.ReadRegularFile(r.s.Home, filepath.Join(dir, entry.Name))
		if err != nil {
			return nil, err
		}
		var value RetainedExecution
		if err := json.Unmarshal(data, &value); err != nil {
			return nil, fmt.Errorf("%s: %w", filepath.Join(dir, entry.Name), err)
		}
		if value.Generation != w.intent.Generation && filepath.Clean(value.Worktree) != filepath.Clean(w.intent.Path) {
			continue
		}
		if (value.Window != "" || value.Session != "") && !r.skipProbe(w, launch, entry.Name, value) {
			out = append(out, value)
		}
	}
	return out, nil
}

// worktreeRepository finds the main repository of the worktree and checks
// that Git registers the worktree there with the recorded branch checked out.
// When the command runs in a checkout, the worktree must share its common Git
// directory.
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

// integrationTarget resolves origin's integration target once per repository.
// A real run fetches it first; a dry run only lists it and reports whether the
// commit is already present locally, so its ancestry can be judged.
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

// taskEvidence lists the commits the common remote holds below the evidence
// prefix of one card, once per pass.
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

// worktreeLocation accepts the two places a generation's worktree can be: the
// client-private location of earlier releases, below the client home, and
// <main>/worktrees/<task>/g<generation> below a project main worktree, whose
// main worktree Git must confirm later. It returns the anchor of the no-follow
// checks and the project main worktree (empty for the client-private place).
func (r *gcRun) worktreeLocation(task string, generation uint64, path string) (anchor, main string, ok bool) {
	if filepath.Clean(path) == legacyWorktreePath(r.root, task, generation) {
		return r.s.Home, "", true
	}
	main, ok = projectWorktreeMain(path, task, generation)
	return main, main, ok
}

// removeEmptyTaskDirectory preserves a checkout within the candidate directory.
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
